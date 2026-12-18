package bridge

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"html/template"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/justn-hyeok/gchat/internal/app"
	"github.com/justn-hyeok/gchat/internal/store"
	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	codeLife     = 10 * time.Minute
	accessLife   = time.Hour
	refreshLife  = 90 * 24 * time.Hour
	refreshGrace = time.Minute
	clientID     = "gchat"
	claudeAI     = "https://claude.ai/api/mcp/auth_callback"
)

// connection is one client the owner approved.
type connection struct {
	ID      string    `json:"id"`
	App     string    `json:"app"`
	Created time.Time `json:"created"`
	Tokens  []tokens  `json:"tokens"`
}

// tokens holds digests only. A connection can have several pairs while a client refreshes.
type tokens struct {
	Access         string    `json:"access"`
	AccessExpires  time.Time `json:"accessExpires"`
	Refresh        string    `json:"refresh"`
	RefreshExpires time.Time `json:"refreshExpires"`
}
type registry struct {
	Code        string       `json:"code,omitempty"`
	CodeExpires time.Time    `json:"codeExpires"`
	Connections []connection `json:"connections"`
}

// connections is the file that serve shares with the connect and disconnect commands.
type connections string

func digest(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:]) }

func (p connections) load() (r registry) {
	if store.Exists(string(p)) {
		store.Must(json.Unmarshal(store.Read(string(p)), &r))
	}
	return r
}

func (p connections) update(fn func(*registry)) {
	defer store.Lock(string(p)+".lock", false)()
	r := p.load()
	fn(&r)
	store.Save(string(p), r)
}

// newCode replaces any earlier connection code.
func (p connections) newCode() string {
	code := rand.Text()[:12]
	p.update(func(r *registry) { r.Code, r.CodeExpires = digest(code), time.Now().Add(codeLife) })
	return code[:4] + "-" + code[4:8] + "-" + code[8:]
}

func (p connections) useCode(code string) (ok bool) {
	want := digest(strings.ToUpper(strings.NewReplacer("-", "", " ", "").Replace(code)))
	if p.load().Code != want { // Wrong guesses never take the lock or write.
		return false
	}
	p.update(func(r *registry) {
		if ok = r.Code == want && time.Now().Before(r.CodeExpires); ok {
			r.Code = ""
		}
	})
	return ok
}

func (c *connection) issue() map[string]any {
	access, refresh := rand.Text(), rand.Text()
	now := time.Now()
	c.Tokens = slices.DeleteFunc(c.Tokens, func(t tokens) bool { return now.After(t.AccessExpires) && now.After(t.RefreshExpires) })
	c.Tokens = append(c.Tokens, tokens{digest(access), now.Add(accessLife), digest(refresh), now.Add(refreshLife)})
	return map[string]any{"access_token": access, "refresh_token": refresh, "token_type": "Bearer", "expires_in": int(accessLife.Seconds())}
}

// find returns the live pair that holds this refresh token.
func (r *registry) find(refresh string) (*connection, *tokens) {
	for i := range r.Connections {
		for j := range r.Connections[i].Tokens {
			if t := &r.Connections[i].Tokens[j]; t.Refresh == refresh && time.Now().Before(t.RefreshExpires) {
				return &r.Connections[i], t
			}
		}
	}
	return nil, nil
}

func (p connections) create(app string) (out map[string]any) {
	p.update(func(r *registry) {
		c := connection{ID: strings.ToLower(rand.Text()[:8]), App: app, Created: time.Now()}
		out = c.issue()
		r.Connections = append(r.Connections, c)
	})
	return out
}

// refresh replaces a refresh token. The old one works for another minute, because clients
// may refresh twice at once or lose the response.
func (p connections) refresh(token string) (out map[string]any) {
	key := digest(token)
	seen := p.load()
	if c, _ := seen.find(key); c == nil { // Unknown tokens never take the lock or write.
		return nil
	}
	p.update(func(r *registry) {
		if c, t := r.find(key); c != nil {
			if end := time.Now().Add(refreshGrace); end.Before(t.RefreshExpires) {
				t.RefreshExpires = end
			}
			out = c.issue()
		}
	})
	return out
}

func (p connections) verify(_ context.Context, token string, _ *http.Request) (*auth.TokenInfo, error) {
	key := digest(token)
	for _, c := range p.load().Connections {
		for _, t := range c.Tokens {
			if t.Access == key {
				return &auth.TokenInfo{UserID: c.ID, Expiration: t.AccessExpires}, nil
			}
		}
	}
	return nil, auth.ErrInvalidToken
}

// bodyTimeout limits how long a client without a token can hold a connection open.
var bodyTimeout = 15 * time.Second

type grant struct {
	redirect, challenge, app string
	expires                  time.Time
}
type host struct {
	base   string
	conns  connections
	mu     sync.Mutex
	grants map[string]grant
}

// receiver names the app behind a redirect address. Other addresses get no codes.
func receiver(redirect string) string {
	switch redirect {
	case claudeAI:
		return "claude.ai"
	case "https://claude.com/api/mcp/auth_callback":
		return "claude.com"
	}
	u, e := url.Parse(redirect)
	if e != nil || u.Scheme != "http" || u.User != nil || u.Fragment != "" {
		return ""
	}
	if h := u.Hostname(); h != "localhost" && h != "127.0.0.1" && h != "::1" {
		return ""
	}
	return "an app on this device"
}

func reply(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func refuse(w http.ResponseWriter, code string) {
	reply(w, http.StatusBadRequest, map[string]string{"error": code})
}

// register is stateless. Every client shares one public ID, and the redirect address decides who gets a code.
func (h *host) register(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Redirects []string `json:"redirect_uris"`
		Name      string   `json:"client_name"`
	}
	if json.NewDecoder(r.Body).Decode(&in) != nil || len(in.Redirects) == 0 {
		refuse(w, "invalid_client_metadata")
		return
	}
	for _, u := range in.Redirects {
		if receiver(u) == "" {
			refuse(w, "invalid_redirect_uri")
			return
		}
	}
	reply(w, http.StatusCreated, map[string]any{
		"client_id": clientID, "client_name": in.Name, "redirect_uris": in.Redirects, "token_endpoint_auth_method": "none",
		"grant_types": []string{"authorization_code", "refresh_token"}, "response_types": []string{"code"},
	})
}

var page = template.Must(template.New("").Parse(`<!doctype html><html lang="en"><meta charset="utf-8"><meta name="viewport" content="width=device-width"><title>Connect gchat</title>
<style>:root{color-scheme:light dark}body{font:17px/1.5 system-ui;max-width:26rem;margin:12vh auto;padding:0 1rem}input,button{font:inherit;box-sizing:border-box;width:100%;padding:.7rem;margin-top:.6rem}</style>
<h1>Connect gchat</h1>
{{if .App}}<p><b>{{.App}}</b> will be able to read your Google Chat and prepare messages. Sending still asks you each time.</p>
<p>Continue only if you started this connection yourself just now.</p>
<p>Run <code>gchat-mcp connect</code> on the computer that hosts gchat, then enter the code.</p>
<form method="post" action="/authorize">{{range $k, $v := .Fields}}<input type="hidden" name="{{$k}}" value="{{$v}}">{{end}}
<label>Connection code<input name="connect_code" autocomplete="off" autocapitalize="characters" required autofocus></label><button>Connect</button></form>{{end}}
{{if .Error}}<p role="alert"><b>{{.Error}}</b></p>{{end}}</html>`))

func (h *host) authorize(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; base-uri 'none'; frame-ancestors 'none'")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Cache-Control", "no-store")
	fields := map[string]string{}
	for _, k := range []string{"response_type", "client_id", "redirect_uri", "code_challenge", "code_challenge_method", "state", "resource"} {
		fields[k] = r.FormValue(k)
	}
	name := receiver(fields["redirect_uri"])
	if name == "" || fields["response_type"] != "code" || fields["client_id"] != clientID || fields["code_challenge_method"] != "S256" ||
		len(fields["code_challenge"]) != 43 || fields["resource"] != "" && fields["resource"] != h.base+"/mcp" {
		w.WriteHeader(http.StatusBadRequest)
		_ = page.Execute(w, map[string]any{"Error": "This connection request is not valid. Start again from your app."})
		return
	}
	view := map[string]any{"App": name, "Fields": fields}
	if r.Method != http.MethodPost {
		_ = page.Execute(w, view)
		return
	}
	if !h.conns.useCode(r.PostFormValue("connect_code")) {
		view["Error"] = "The code is wrong, used or expired. Run gchat-mcp connect for a new one."
		w.WriteHeader(http.StatusForbidden)
		_ = page.Execute(w, view)
		return
	}
	code := rand.Text()
	h.mu.Lock()
	h.grants[digest(code)] = grant{fields["redirect_uri"], fields["code_challenge"], name, time.Now().Add(time.Minute)}
	h.mu.Unlock()
	u, _ := url.Parse(fields["redirect_uri"])
	q := u.Query()
	q.Set("code", code)
	if fields["state"] != "" {
		q.Set("state", fields["state"])
	}
	u.RawQuery = q.Encode()
	w.Header().Set("Location", u.String())
	w.WriteHeader(http.StatusSeeOther)
}

func (h *host) token(w http.ResponseWriter, r *http.Request) {
	var out map[string]any
	switch r.PostFormValue("grant_type") {
	case "authorization_code":
		key := digest(r.PostFormValue("code"))
		h.mu.Lock()
		g, ok := h.grants[key]
		delete(h.grants, key)
		h.mu.Unlock()
		sum := sha256.Sum256([]byte(r.PostFormValue("code_verifier")))
		if ok && time.Now().Before(g.expires) && g.redirect == r.PostFormValue("redirect_uri") && g.challenge == base64.RawURLEncoding.EncodeToString(sum[:]) {
			out = h.conns.create(g.app)
		}
	case "refresh_token":
		out = h.conns.refresh(r.PostFormValue("refresh_token"))
	default:
		refuse(w, "unsupported_grant_type")
		return
	}
	if out == nil {
		refuse(w, "invalid_grant")
		return
	}
	reply(w, http.StatusOK, out)
}

func registryOf(a *app.App) connections {
	return connections(filepath.Join(a.Dir, "connections.json"))
}

// Handler serves MCP over HTTP at base/mcp to clients the owner approved.
func Handler(a *app.App, base string) http.Handler {
	h := &host{base: base, conns: registryOf(a), grants: map[string]grant{}}
	s := mcp.NewServer(&mcp.Implementation{Name: "gchat", Version: app.Version}, &mcp.ServerOptions{Instructions: instructions})
	addTools(s, a, true)
	// Stateless is what lets clients use the protocol version that can ask the user for approval.
	// Every MCP request carries a token, so the localhost host name check would only break reverse proxies.
	streams := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return s }, &mcp.StreamableHTTPOptions{Stateless: true, DisableLocalhostProtection: true})
	meta := base + "/.well-known/oauth-protected-resource/mcp"
	resource := func(w http.ResponseWriter, _ *http.Request) {
		reply(w, http.StatusOK, map[string]any{"resource": base + "/mcp", "authorization_servers": []string{base}, "bearer_methods_supported": []string{"header"}})
	}
	m := http.NewServeMux()
	approved := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = http.NewResponseController(w).SetReadDeadline(time.Time{}) // Calls may wait for the user.
		streams.ServeHTTP(w, r)
	})
	m.Handle("/mcp", auth.RequireBearerToken(h.conns.verify, &auth.RequireBearerTokenOptions{ResourceMetadataURL: meta})(approved))
	m.HandleFunc("GET /.well-known/oauth-protected-resource", resource)
	m.HandleFunc("GET /.well-known/oauth-protected-resource/mcp", resource)
	m.HandleFunc("GET /.well-known/oauth-authorization-server", func(w http.ResponseWriter, _ *http.Request) {
		reply(w, http.StatusOK, map[string]any{
			"issuer": base, "authorization_endpoint": base + "/authorize", "token_endpoint": base + "/token", "registration_endpoint": base + "/register",
			"response_types_supported": []string{"code"}, "grant_types_supported": []string{"authorization_code", "refresh_token"},
			"code_challenge_methods_supported": []string{"S256"}, "token_endpoint_auth_methods_supported": []string{"none"},
		})
	})
	m.HandleFunc("POST /register", h.register)
	m.HandleFunc("GET /authorize", h.authorize)
	m.HandleFunc("POST /authorize", h.authorize)
	m.HandleFunc("POST /token", h.token)
	limited := http.MaxBytesHandler(m, 1<<20)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(bodyTimeout))
		limited.ServeHTTP(w, r)
	})
}

func publicURL(s string) (string, error) {
	u, e := url.Parse(s)
	if e != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || strings.Trim(u.Path, "/") != "" || u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("--url must look like https://chat.example.com")
	}
	return "https://" + strings.TrimSuffix(strings.ToLower(u.Host), ":443"), nil
}

func serve(a *app.App, args []string, out io.Writer) error {
	f := flag.NewFlagSet("gchat-mcp serve", flag.ContinueOnError)
	address := f.String("url", "", "public https address, without a path")
	listen := f.String("listen", "127.0.0.1:8787", "local address that your HTTPS proxy or tunnel forwards to")
	if e := f.Parse(args); e != nil {
		return e
	}
	base, e := publicURL(*address)
	if e != nil {
		return e
	}
	l, e := net.Listen("tcp", *listen)
	if e != nil {
		return e
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	srv := &http.Server{Handler: Handler(a, base), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute}
	go func() { <-ctx.Done(); srv.Close() }()
	fmt.Fprintf(out, "Connector URL: %s/mcp\nListening on %s\n", base, l.Addr())
	if e := srv.Serve(l); !errors.Is(e, http.ErrServerClosed) {
		return e
	}
	return nil
}

// Command runs the hosting commands. It reports false for anything else.
func Command(a *app.App, args []string, out io.Writer) (known bool, err error) {
	defer func() {
		if recover() != nil {
			err = errors.New("cannot read or write the gchat profile")
		}
	}()
	switch args[0] {
	case "serve":
		return true, serve(a, args[1:], out)
	case "connect":
		fmt.Fprintf(out, "%s\nEnter this code on the approval page within 10 minutes. It works once.\n", registryOf(a).newCode())
	case "connections":
		for _, c := range registryOf(a).load().Connections {
			var end time.Time
			for _, t := range c.Tokens {
				if t.RefreshExpires.After(end) {
					end = t.RefreshExpires
				}
			}
			fmt.Fprintf(out, "%s\t%s\tsince %s\texpires %s\n", c.ID, c.App, c.Created.Format(time.DateOnly), end.Format(time.DateOnly))
		}
	case "disconnect":
		if len(args) != 2 {
			return true, errors.New("usage: gchat-mcp disconnect ID")
		}
		found := false
		registryOf(a).update(func(r *registry) {
			kept := []connection{}
			for _, c := range r.Connections {
				if c.ID == args[1] {
					found = true
				} else {
					kept = append(kept, c)
				}
			}
			r.Connections = kept
		})
		if !found {
			return true, errors.New("no such connection. Run gchat-mcp connections")
		}
		fmt.Fprintln(out, "Disconnected", args[1])
	default:
		return false, nil
	}
	return true, nil
}

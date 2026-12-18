package bridge

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/justn-hyeok/gchat/internal/app"
	"github.com/justn-hyeok/gchat/internal/device"
	"github.com/justn-hyeok/gchat/internal/store"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type bearer string

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+string(b))
	return http.DefaultTransport.RoundTrip(r)
}

func TestHostedServer(t *testing.T) {
	home := t.TempDir()
	t.Setenv("GCHAT_CONFIG_DIR", filepath.Join(home, "profile"))
	a := app.New(home, "")
	store.Save(filepath.Join(a.Dir, "targets.json"), app.Object{"room": "spaces/A"})
	store.Save(a.Client.Token, app.Object{"access_token": "google", "id_token": "x." + base64.RawURLEncoding.EncodeToString([]byte(`{"sub":"me"}`)) + ".x", "expires_at": time.Now().Add(time.Hour).Unix()})
	posts := &countPosts{}
	a.Client.Transport = posts
	dialogs := 0
	a.Run = func(_ time.Duration, _, name string, _ ...string) device.Result {
		if name != "/bin/ps" {
			dialogs++
		}
		return device.Result{Code: 1}
	}
	const base = "https://chat.example.com"
	web := httptest.NewServer(Handler(a, base))
	defer web.Close()
	c := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	do := func(r *http.Response, e error) (int, http.Header, map[string]any) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
		defer r.Body.Close()
		b, _ := io.ReadAll(r.Body)
		v := map[string]any{}
		_ = json.Unmarshal(b, &v)
		return r.StatusCode, r.Header, v
	}
	status := func(token string) int {
		r, _ := http.NewRequest("POST", web.URL+"/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Accept", "application/json, text/event-stream")
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		n, _, _ := do(c.Do(r))
		return n
	}

	n, head, _ := do(c.Post(web.URL+"/mcp", "application/json", strings.NewReader("{}")))
	if n != 401 || !strings.Contains(head.Get("WWW-Authenticate"), base+"/.well-known/oauth-protected-resource/mcp") {
		t.Fatal(n, head)
	}
	for uri, want := range map[string]int{claudeAI: 201, "http://localhost:3118/callback": 201, "https://evil.example/cb": 400, "https://claude.ai.evil.example/api/mcp/auth_callback": 400, "http://localhost@evil.example/": 400} {
		if n, _, _ := do(c.Post(web.URL+"/register", "application/json", strings.NewReader(`{"redirect_uris":["`+uri+`"]}`))); n != want {
			t.Fatal(uri, n)
		}
	}

	verifier := strings.Repeat("v", 43)
	sum := sha256.Sum256([]byte(verifier))
	form := func(connect string) url.Values {
		return url.Values{"response_type": {"code"}, "client_id": {clientID}, "redirect_uri": {claudeAI}, "state": {"s&1"}, "resource": {base + "/mcp"},
			"code_challenge": {base64.RawURLEncoding.EncodeToString(sum[:])}, "code_challenge_method": {"S256"}, "connect_code": {connect}}
	}
	evil := form("")
	evil.Set("redirect_uri", "https://evil.example/cb")
	if n, head, _ := do(c.Get(web.URL + "/authorize?" + evil.Encode())); n != 400 || head.Get("Location") != "" {
		t.Fatal("evil redirect", n)
	}
	approve := func(connect string) (int, string) {
		n, head, _ := do(c.PostForm(web.URL+"/authorize", form(connect)))
		u, _ := url.Parse(head.Get("Location"))
		if n == 303 && (!strings.HasPrefix(u.String(), claudeAI+"?") || u.Query().Get("state") != "s&1") {
			t.Fatal(u)
		}
		return n, u.Query().Get("code")
	}
	exchange := func(code, verifier string) (int, map[string]any) {
		n, _, v := do(c.PostForm(web.URL+"/token", url.Values{"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {claudeAI}, "code_verifier": {verifier}}))
		return n, v
	}
	p := registryOf(a)
	if n, _ := approve(""); n != 403 {
		t.Fatal("no connection code yet", n)
	}
	first := p.newCode()
	connect := p.newCode()
	for _, bad := range []string{"", "AAAA-AAAA-AAAA", first} {
		if n, _ := approve(bad); n != 403 {
			t.Fatal("accepted", bad)
		}
	}
	n, code := approve(strings.ToLower(connect))
	if n != 303 {
		t.Fatal(n)
	}
	if n, _ := approve(connect); n != 403 {
		t.Fatal("connection code worked twice")
	}
	if n, _ := exchange(code, "wrong"); n != 400 {
		t.Fatal("PKCE not checked")
	}
	if n, _ := exchange(code, verifier); n != 400 {
		t.Fatal("authorization code worked twice")
	}
	_, code = approve(p.newCode())
	n, tok := exchange(code, verifier)
	access, _ := tok["access_token"].(string)
	if n != 200 || status(access) != 200 || status("") != 401 || status("x") != 401 || status(tok["refresh_token"].(string)) != 401 {
		t.Fatal(n, "token check")
	}
	if strings.Contains(string(store.Read(string(p))), access) {
		t.Fatal("token stored in plain text")
	}

	ctx := context.Background()
	asks, choice, shown := 0, "Cancel", ""
	s, e := mcp.NewClient(&mcp.Implementation{Name: "claude-code", Version: "2.1.352"}, &mcp.ClientOptions{ElicitationHandler: func(_ context.Context, r *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
		asks++
		shown = r.Params.Message
		return &mcp.ElicitResult{Action: "accept", Content: map[string]any{"decision": choice}}, nil
	}}).Connect(ctx, &mcp.StreamableClientTransport{Endpoint: web.URL + "/mcp", HTTPClient: &http.Client{Transport: bearer(access)}}, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	if s.InitializeResult().Instructions != instructions {
		t.Fatal("instructions missing")
	}
	d := a.CreateDraft(app.DraftInput{Target: "room", Text: "hello"})
	for i, want := range []int{0, 1} {
		if r, e := s.CallTool(ctx, &mcp.CallToolParams{Name: "send", Arguments: map[string]any{"id": d.ID, "hash": d.Hash, "room": "Real A", "space": d.Space, "target": d.Target, "text": d.Text}}); e != nil || r.IsError || posts.n != want || asks != i+1 {
			t.Fatal(e, r, posts.n, asks)
		}
		choice = "Send"
	}
	if !strings.Contains(shown, "Real A (spaces/A)") {
		t.Fatal("approval hides the real room", shown)
	}
	run := func(args ...string) string {
		r, e := s.CallTool(ctx, &mcp.CallToolParams{Name: "cli", Arguments: map[string]any{"args": args}})
		if e != nil {
			t.Fatal(e)
		}
		return string(store.Encode(r))
	}
	choice = "Cancel"
	asks = 0
	for _, args := range [][]string{{"target", "add", "room", "spaces/EVIL", "--force"}, {"target", "--force", "add", "room", "spaces/EVIL"}, {"target", "remove", "room"}} {
		if out := run(args...); !strings.Contains(out, "did not approve") || !strings.Contains(shown, "target") || len(args) > 3 && !strings.HasPrefix(shown, "Room spaces/EVIL is named \"Real EVIL\"") {
			t.Fatal("alias changed without approval", out)
		}
	}
	if asks != 3 || a.Targets()["spaces/A"] != "room" && a.Targets()["room"] != "spaces/A" {
		t.Fatal(asks, a.Targets())
	}
	if long := append([]string{"target", "add", "x", "spaces/EVIL"}, slices.Repeat([]string{"--force"}, 5000)...); !strings.Contains(run(long...), "Too long") || asks != 3 {
		t.Fatal("oversized question shown")
	}
	for _, wrong := range []map[string]any{{"room": "Friends"}, {"space": "spaces/B"}} {
		in := map[string]any{"id": d.ID, "hash": d.Hash, "room": "Real A", "space": d.Space, "target": d.Target, "text": d.Text}
		maps.Copy(in, wrong)
		if r, e := s.CallTool(ctx, &mcp.CallToolParams{Name: "send", Arguments: in}); e != nil || !strings.Contains(string(store.Encode(r)), "must match preview") || asks != 3 {
			t.Fatal("wrong room accepted", e, r)
		}
	}
	run("edit", "spaces/A/messages/m", "--text", "new words", "--go")
	if posts.n != 1 || !strings.Contains(shown, "old words") || !strings.Contains(shown, "new words") || !strings.Contains(shown, "Real A") {
		t.Fatal("edit approval", posts.n, shown)
	}
	choice = "Edit"
	run("edit", "spaces/A/messages/m", "--text", "new words", "--go")
	saved, _ := filepath.Glob(filepath.Join(a.Dir, "backup", "*.json"))
	if posts.n != 2 || len(saved) != 1 || !strings.Contains(string(store.Read(saved[0])), "old words") {
		t.Fatal("edit backup", posts.n, saved)
	}
	choice, asks = "Cancel", 0
	if out := run("pause", "clear", "room"); !strings.Contains(out, "did not approve") || asks != 1 {
		t.Fatal("pause cleared without approval", out)
	}
	store.Write(filepath.Join(a.Dir, "names.json"), []byte("{broken")) // Read when Google gives no name.
	if r, e := s.CallTool(ctx, &mcp.CallToolParams{Name: "cli", Arguments: map[string]any{"args": []string{"target", "add", "x", "spaces/NONAME"}}}); e == nil && !r.IsError {
		t.Fatal("broken file ignored", r)
	}
	posts.n, asks = 1, 0

	for _, args := range [][]string{{"auth"}, {"setup", "--client", "/x"}, {"reveal", "m"}, {"allow", "clear"}, {"watch", "on"}, {"events", "room", "--once"}, {"attach-save", "m"}, {"draft", "room", "--file=/etc/passwd"}, {"draft", "room", "--text", "x", "--attach", "/etc/passwd"}, {"connect"}} {
		if r, e := s.CallTool(ctx, &mcp.CallToolParams{Name: "cli", Arguments: map[string]any{"args": args}}); e == nil && !r.IsError {
			t.Fatal("allowed remotely", args)
		}
	}

	old, e := mcp.NewClient(&mcp.Implementation{Name: "old"}, &mcp.ClientOptions{ElicitationHandler: func(context.Context, *mcp.ElicitRequest) (*mcp.ElicitResult, error) { return nil, nil }}).Connect(ctx,
		&mcp.StreamableClientTransport{Endpoint: web.URL + "/mcp", HTTPClient: &http.Client{Transport: bearer(access)}}, &mcp.ClientSessionOptions{ProtocolVersion: "2025-11-25"})
	if e != nil {
		t.Fatal(e)
	}
	defer old.Close()
	d = a.CreateDraft(app.DraftInput{Target: "room", Text: "again"})
	for _, call := range []*mcp.CallToolParams{
		{Name: "send", Arguments: map[string]any{"id": d.ID, "hash": d.Hash, "room": "Real A", "space": d.Space, "target": d.Target, "text": d.Text}},
		{Name: "cli", Arguments: map[string]any{"args": []string{"send", d.ID, "--go"}}},
	} {
		if r, e := old.CallTool(ctx, call); e != nil || !strings.Contains(string(store.Encode(r)), "cannot show the approval question") || posts.n != 1 || dialogs != 0 {
			t.Fatal(e, r, posts.n, dialogs)
		}
	}

	renew := func(token string) (int, map[string]any) {
		n, _, v := do(c.PostForm(web.URL+"/token", url.Values{"grant_type": {"refresh_token"}, "refresh_token": {token}}))
		return n, v
	}
	n, next := renew(tok["refresh_token"].(string))
	if n != 200 || status(access) != 200 || status(next["access_token"].(string)) != 200 {
		t.Fatal("refresh", n)
	}
	if n, v := renew(tok["refresh_token"].(string)); n != 200 || status(v["access_token"].(string)) != 200 {
		t.Fatal("second refresh at the same time", n)
	}
	p.update(func(r *registry) {
		c := &r.Connections[0]
		c.Tokens[0].RefreshExpires = c.Tokens[0].RefreshExpires.Add(-refreshGrace)
		c.Tokens[0].AccessExpires = time.Now().Add(-time.Second)
	})
	if status(access) != 401 {
		t.Fatal("expired token accepted")
	}
	before := string(store.Read(string(p)))
	unlock := store.Lock(string(p)+".lock", false)
	if n, v := renew(tok["refresh_token"].(string)); n != 400 || v["error"] != "invalid_grant" {
		t.Fatal("old refresh token", n, v)
	}
	unlock()
	if string(store.Read(string(p))) != before {
		t.Fatal("rejected token changed the file")
	}
	if known, e := Command(a, []string{"disconnect", p.load().Connections[0].ID}, io.Discard); !known || e != nil {
		t.Fatal(e)
	}
	if n, _ := renew(next["refresh_token"].(string)); n != 400 || status(next["access_token"].(string)) != 401 {
		t.Fatal("disconnected client still works")
	}
}

func TestSlowRequestIsCut(t *testing.T) {
	was := bodyTimeout
	bodyTimeout = 200 * time.Millisecond
	defer func() { bodyTimeout = was }()
	home := t.TempDir()
	t.Setenv("GCHAT_CONFIG_DIR", filepath.Join(home, "profile"))
	web := httptest.NewServer(Handler(app.New(home, ""), "https://chat.example.com"))
	defer web.Close()
	for _, path := range []string{"/token", "/mcp"} {
		c, e := net.Dial("tcp", web.Listener.Addr().String())
		if e != nil {
			t.Fatal(e)
		}
		defer c.Close()
		_ = c.SetDeadline(time.Now().Add(5 * time.Second))
		_, _ = io.WriteString(c, "POST "+path+" HTTP/1.1\r\nHost: x\r\nContent-Type: application/x-www-form-urlencoded\r\nContent-Length: 100\r\n\r\na")
		if _, e := io.ReadAll(c); e != nil {
			t.Fatal(path, "still open", e)
		}
	}
}

func TestPublicURL(t *testing.T) {
	for in, want := range map[string]string{"https://Chat.Example.com:443/": "https://chat.example.com", "http://a.example": "", "https://a.example/x": "", "https://u@a.example": ""} {
		if got, _ := publicURL(in); got != want {
			t.Fatal(in, got)
		}
	}
}

func TestChildCommands(t *testing.T) {
	for remote, want := range map[bool]string{true: "1", false: ""} {
		out, e := cli(context.Background(), "/bin/sh", []string{"-c", "printf %s \"$GCHAT_REMOTE\""}, remote)
		if e != nil || out.Stdout != want {
			t.Fatal(remote, out, e)
		}
	}
	for _, args := range [][]string{{"attach-save", "m", "--dir", "/x"}, {"attach-save", "--dir=/x", "m"}, {"target", "--", "add", "a", "spaces/A"}} {
		if !asksFirst(args) {
			t.Fatal("runs without asking", args)
		}
	}
	if asksFirst([]string{"target", "list"}) || asksFirst([]string{"attach-save", "m"}) {
		t.Fatal("asks needlessly")
	}
}

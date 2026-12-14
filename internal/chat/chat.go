package chat

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/deadpool-cant-die/gchat/internal/store"
)

type Object = store.Object
type Client struct {
	Secret, Token string
	Transport     http.RoundTripper
	Context       context.Context
	Slots         chan struct{}
}
type Failure struct {
	Status  int
	Message string
}

func (f Failure) Error() string { return f.Message }

func fail(msg string) { panic(Failure{0, msg}) }

func str(o Object, k string) string { s, _ := o[k].(string); return s }

func number(o Object, k string, fallback float64) float64 {
	if n, ok := o[k].(float64); ok {
		return n
	}
	return fallback
}

func now() float64 { return float64(time.Now().UnixMicro()) / 1e6 }

func (c *Client) credentials() Object {
	x := store.Load(c.Secret)
	if v, ok := x["installed"].(Object); ok {
		return v
	}
	fail("Run gchat setup --client FILE")
	return nil
}

func (c *Client) request(method, endpoint, contentType, token string, body io.Reader, timeout time.Duration, limit int64) ([]byte, string) {
	ctx := c.Context
	if ctx == nil {
		ctx = context.Background()
	}
	if c.Slots != nil {
		select {
		case c.Slots <- struct{}{}:
			defer func() { <-c.Slots }()
		case <-ctx.Done():
			fail("요청 시간 초과")
		}
	}
	req, e := http.NewRequestWithContext(ctx, method, endpoint, body)
	if e != nil {
		fail("유효하지 않은 주소")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	h := http.Client{Timeout: timeout, Transport: c.Transport, CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if method != "GET" || r.URL.Scheme != "https" || len(via) > 5 {
			return http.ErrUseLastResponse
		}
		if r.URL.Host != req.URL.Host {
			return http.ErrUseLastResponse
		}
		return nil
	}}
	res, e := h.Do(req)
	if e != nil {
		fail("네트워크 요청 실패")
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		if contentType == "application/x-www-form-urlencoded" {
			fail(fmt.Sprintf("OAuth %d", res.StatusCode))
		}
		panic(Failure{res.StatusCode, fmt.Sprintf("API %d: %s", res.StatusCode, http.StatusText(res.StatusCode))})
	}
	b, e := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if e != nil || int64(len(b)) > limit {
		fail("응답을 읽지 못함")
	}
	return b, res.Header.Get("Content-Type")
}

func decode(b []byte) Object {
	var v Object
	if json.Unmarshal(b, &v) != nil || v == nil {
		fail("잘못된 API 응답")
	}
	return v
}

func (c *Client) tokenPath() string { return c.Token }

func (c *Client) exchange(cred, old Object, q url.Values) string {
	endpoint := str(cred, "token_uri")
	if endpoint != "https://oauth2.googleapis.com/token" {
		fail("OAuth 주소 오류")
	}
	q.Set("client_id", str(cred, "client_id"))
	q.Set("client_secret", str(cred, "client_secret"))
	b, _ := c.request("POST", endpoint, "application/x-www-form-urlencoded", "", strings.NewReader(q.Encode()), 30*time.Second, 1<<20)
	tok := decode(b)
	if str(tok, "access_token") == "" {
		fail("토큰 갱신 실패")
	}
	for k, v := range tok {
		old[k] = v
	}
	old["expires_at"] = now() + number(tok, "expires_in", 3600) - 60
	store.Save(c.tokenPath(), old)
	return str(tok, "access_token")
}

func (c *Client) access() string {
	p := c.tokenPath()
	tok := store.Load(p)
	if len(tok) == 0 {
		fail("토큰 없음: 먼저 gchat auth")
	}
	if now() > number(tok, "expires_at", 0) {
		defer store.Lock(p+".lock", false)()
		tok = store.Load(p)
		if now() > number(tok, "expires_at", 0) {
			if str(tok, "refresh_token") == "" {
				fail("토큰 없음: 먼저 gchat auth")
			}
			return c.exchange(c.credentials(), tok, url.Values{"refresh_token": {str(tok, "refresh_token")}, "grant_type": {"refresh_token"}})
		}
	}
	t := str(tok, "access_token")
	if t == "" {
		fail("토큰 없음: 먼저 gchat auth")
	}
	return t
}

func random(n int) string {
	b := make([]byte, n)
	_, e := rand.Read(b)
	store.Must(e)
	return base64.RawURLEncoding.EncodeToString(b)
}

func (c *Client) Auth(login, domain string, open func(string)) {
	cred := c.credentials()
	verifier, state := random(64), random(16)
	digest := sha256.Sum256([]byte(verifier))
	l, e := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	store.Must(e)
	defer l.Close()
	redirect := "http://" + l.Addr().String()
	scopes := []string{"openid", "email"}
	for _, s := range []string{"messages", "spaces", "memberships.readonly", "customemojis.readonly"} {
		scopes = append(scopes, "https://www.googleapis.com/auth/chat."+s)
	}
	q := url.Values{"client_id": {str(cred, "client_id")}, "redirect_uri": {redirect}, "response_type": {"code"}, "scope": {strings.Join(scopes, " ")}, "access_type": {"offline"}, "prompt": {"consent"}, "state": {state}, "code_challenge": {base64.RawURLEncoding.EncodeToString(digest[:])}, "code_challenge_method": {"S256"}}
	if login != "" {
		q.Set("login_hint", login)
	}
	if domain != "" {
		q.Set("hd", domain)
	}
	endpoint := str(cred, "auth_uri")
	if endpoint != "https://accounts.google.com/o/oauth2/auth" && endpoint != "https://accounts.google.com/o/oauth2/v2/auth" {
		fail("OAuth 주소 오류")
	}
	got := make(chan url.Values, 1)
	srv := &http.Server{ReadHeaderTimeout: 10 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		v := r.URL.Query()
		if v.Get("state") != state || r.Method != "GET" || (!v.Has("code") && !v.Has("error")) {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		fmt.Fprint(w, "gchat: 승인 완료. 이 탭은 닫아도 됩니다.")
		select {
		case got <- v:
		default:
		}
	})}
	defer srv.Close()
	go func() {
		if e := srv.Serve(l); e != http.ErrServerClosed {
			select {
			case got <- nil:
			default:
			}
		}
	}()
	link := endpoint + "?" + q.Encode()
	open(link)
	var v url.Values
	select {
	case v = <-got:
	case <-time.After(300 * time.Second):
		fail("OAuth timeout")
	}
	if v.Get("state") != state {
		fail("state 불일치, 승인 중단")
	}
	if v.Has("error") || v.Get("code") == "" {
		fail("승인 거부")
	}
	defer store.Lock(c.tokenPath()+".lock", false)()
	c.exchange(cred, Object{}, url.Values{"code": {v.Get("code")}, "redirect_uri": {redirect}, "grant_type": {"authorization_code"}, "code_verifier": {verifier}})
	fmt.Println("Signed in")
}

const base = "https://chat.googleapis.com/"

func (c *Client) API(method, path string, data Object, query map[string]string) Object {
	if strings.ContainsAny(path, "?#\\%") || strings.Contains("/"+path+"/", "/../") || strings.Contains("/"+path+"/", "/./") {
		fail("잘못된 리소스 경로")
	}
	q := url.Values{}
	for k, v := range query {
		q.Set(k, v)
	}
	u := base + "v1/" + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	var body io.Reader
	if data != nil {
		body = bytes.NewReader(store.Encode(data))
	}
	b, _ := c.request(method, u, "application/json; charset=UTF-8", c.access(), body, 30*time.Second, 64<<20)
	if method == "DELETE" && len(b) == 0 {
		return Object{}
	}
	return decode(b)
}

func (c *Client) Upload(space, contentType string, body io.Reader) Object {
	b, _ := c.request("POST", base+"upload/v1/"+space+"/attachments:upload?uploadType=multipart", contentType, c.access(), body, 600*time.Second, 2<<20)
	return decode(b)
}

func (c *Client) Media(resource string) []byte {
	b, _ := c.request("GET", base+"v1/media/"+resource+"?alt=media", "", c.access(), nil, 600*time.Second, 200<<20)
	return b
}

func (c *Client) Image(uri string) ([]byte, string) {
	u, err := url.Parse(uri)
	if err != nil || u.Scheme != "https" || !(strings.HasSuffix(u.Host, ".googleusercontent.com") || strings.HasSuffix(u.Host, ".googleapis.com") || strings.HasSuffix(u.Host, ".google.com")) {
		fail("https 아닌 그림 주소라 받지 않음")
	}
	return c.request("GET", uri, "", "", nil, 30*time.Second, 5<<20)
}

// The subject comes only from the HTTPS token exchange and labels messages in the UI.
func (c *Client) Subject() string {
	parts := strings.Split(str(store.Load(c.Token), "id_token"), ".")
	if len(parts) != 3 {
		return ""
	}
	b, e := base64.RawURLEncoding.DecodeString(parts[1])
	if e != nil {
		return ""
	}
	var claims struct{ Sub string }
	if json.Unmarshal(b, &claims) != nil || claims.Sub == "" {
		return ""
	}
	return "users/" + claims.Sub
}

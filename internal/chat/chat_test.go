package chat

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"testing"
	"time"

	"github.com/deadpool-cant-die/gchat/internal/store"
)

type oauthMock struct{ t *testing.T }

func (m oauthMock) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Host != "oauth2.googleapis.com" || r.Method != "POST" || r.ParseForm() != nil || r.Form.Get("code_verifier") == "" {
		m.t.Fatal("invalid exchange")
	}
	data := store.Encode(Object{"access_token": m.t.Name()})
	return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(bytes.NewReader(data))}, nil
}

func TestOAuthLoopback(t *testing.T) {
	t.Setenv("GCHAT_NO_BROWSER", "")
	dir := t.TempDir()
	c := Client{Token: filepath.Join(dir, "session"), Secret: filepath.Join(dir, "client"), Transport: oauthMock{t}, Context: context.Background()}
	store.Save(c.Secret, Object{"installed": Object{"auth_uri": "https://accounts.google.com/o/oauth2/auth", "token_uri": "https://oauth2.googleapis.com/token"}})
	c.Auth("", "", func(link string) {
		u, e := url.Parse(link)
		store.Must(e)
		q := u.Query()
		if q.Get("state") == "" || q.Get("code_challenge_method") != "S256" || q.Get("code_challenge") == "" {
			t.Fatal("missing PKCE or state")
		}
		h := http.Client{Timeout: time.Second, Transport: &http.Transport{}}
		for _, state := range []string{"invalid", q.Get("state")} {
			r, e := h.Get(q.Get("redirect_uri") + "?" + url.Values{"state": {state}, "code": {t.Name()}}.Encode())
			store.Must(e)
			r.Body.Close()
			if (state == "invalid") != (r.StatusCode == 404) {
				t.Fatal("bad state handling")
			}
		}
	})
	if c.access() != t.Name() {
		t.Fatal("session not persisted")
	}
}

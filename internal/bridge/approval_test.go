package bridge

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"path"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/justn-hyeok/gchat/internal/app"
	"github.com/justn-hyeok/gchat/internal/device"
	"github.com/justn-hyeok/gchat/internal/store"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type countPosts struct{ n int }

func (c *countPosts) RoundTrip(r *http.Request) (*http.Response, error) {
	if path.Base(r.URL.Path) == "NONAME" {
		return &http.Response{StatusCode: 500, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("{}"))}, nil
	}
	if r.Method == "GET" {
		body := `{"name":"` + strings.TrimPrefix(r.URL.Path, "/v1/") + `","displayName":"Real ` + path.Base(r.URL.Path) + `","spaceType":"SPACE","text":"old words","sender":{"name":"users/me"}}`
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}, nil
	}
	c.n++
	return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(bytes.NewReader([]byte(`{"name":"spaces/A/messages/sent"}`)))}, nil
}

func first(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func TestApprovalRoutes(t *testing.T) {
	answer := func(action string, content map[string]any) *mcp.ElicitResult {
		return &mcp.ElicitResult{Action: action, Content: content}
	}
	for _, c := range []struct {
		name, client, version string
		protocol              string
		reply                 *mcp.ElicitResult
		dialog, file, tamper  bool
		instant               bool
		viaCLI, sent          bool
		asks, dialogs         int
	}{
		{name: "chosen in client", client: "codex", reply: answer("accept", map[string]any{"decision": "Send"}), sent: true, asks: 1},
		{name: "chosen through cli", client: "codex", reply: answer("accept", map[string]any{"decision": "Send"}), viaCLI: true, sent: true, asks: 1},
		{name: "cancel chosen", client: "codex", reply: answer("accept", map[string]any{"decision": "Cancel"}), asks: 1},
		{name: "automatic empty accept", client: "codex", reply: answer("accept", map[string]any{}), asks: 1},
		{name: "declined", client: "codex", reply: answer("decline", nil), dialog: true, asks: 1},
		{name: "declined through cli", client: "codex", reply: answer("decline", nil), dialog: true, viaCLI: true, asks: 1},
		{name: "new protocol", client: "codex", protocol: "2026-07-28", reply: answer("accept", map[string]any{"decision": "Send"}), sent: true, asks: 1},
		{name: "new protocol through cli", client: "codex", protocol: "2026-07-28", reply: answer("accept", map[string]any{"decision": "Send"}), viaCLI: true, sent: true, asks: 1},
		{name: "new protocol empty accept", client: "codex", protocol: "2026-07-28", reply: answer("accept", map[string]any{}), asks: 1},
		{name: "new protocol declined", client: "codex", protocol: "2026-07-28", reply: answer("decline", nil), asks: 1},
		{name: "declined by policy, dialog approves", client: "codex", protocol: "2026-07-28", reply: answer("decline", nil), instant: true, dialog: true, sent: true, asks: 1, dialogs: 1},
		{name: "declined by policy, dialog refuses", client: "codex", reply: answer("decline", nil), instant: true, asks: 1, dialogs: 1},
		{name: "instant empty accept", client: "codex", reply: answer("accept", map[string]any{}), instant: true, dialog: true, asks: 1},
		{name: "no client support", client: "other", dialog: true, sent: true, dialogs: 1},
		{name: "tool prompt", client: "claude-code", version: "2.1.352", sent: true},
		{name: "old client", client: "claude-code", version: "2.1.351", dialogs: 1},
		{name: "tool prompt with attachment", client: "claude-code", version: "2.2.0", file: true, dialogs: 1},
		{name: "tool prompt does not cover cli", client: "claude-code", version: "2.1.352", viaCLI: true, dialogs: 1},
		{name: "text differs from draft", client: "claude-code", version: "2.1.352", tamper: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("GCHAT_CONFIG_DIR", filepath.Join(home, "profile"))
			a := app.New(home, "")
			store.Save(filepath.Join(a.Dir, "targets.json"), app.Object{"room": "spaces/A"})
			store.Save(a.Client.Token, app.Object{"access_token": t.Name(), "expires_at": time.Now().Add(time.Hour).Unix()})
			posts, dialogs, asks := &countPosts{}, 0, 0
			a.Client.Transport = posts
			a.Run = func(_ time.Duration, _, name string, _ ...string) device.Result {
				if name == "/bin/ps" {
					return device.Result{}
				}
				dialogs++
				if c.dialog {
					return device.Result{Out: "Send"}
				}
				return device.Result{Code: 1}
			}
			in := app.DraftInput{Target: "room", Text: "hello"}
			if c.file {
				in.Files = []string{filepath.Join(home, "note.txt")}
				store.Write(in.Files[0], []byte("note"))
			}
			d := a.CreateDraft(in)

			ctx, cancel := context.WithCancel(context.Background())
			near, far := mcp.NewInMemoryTransports()
			done := make(chan error, 1)
			go func() { done <- Run(ctx, a, far) }()
			opts := &mcp.ClientOptions{}
			if c.reply != nil {
				opts.ElicitationHandler = func(context.Context, *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
					asks++
					if !c.instant {
						time.Sleep(tooFast + 50*time.Millisecond)
					}
					return c.reply, nil
				}
			}
			s, e := mcp.NewClient(&mcp.Implementation{Name: c.client, Version: c.version}, opts).Connect(ctx, near, &mcp.ClientSessionOptions{ProtocolVersion: first(c.protocol, "2025-11-25")})
			if e != nil {
				t.Fatal(e)
			}
			text := d.Text
			if c.tamper {
				text = "harmless"
			}
			call := &mcp.CallToolParams{Name: "send", Arguments: map[string]any{"id": d.ID, "hash": d.Hash, "room": "Real A", "space": d.Space, "target": d.Target, "text": text}}
			if c.viaCLI {
				call = &mcp.CallToolParams{Name: "cli", Arguments: map[string]any{"args": []string{"send", d.ID, "--go"}}}
			}
			// An answer that breaks the schema may surface as a call error. What matters is that nothing is posted.
			if r, e := s.CallTool(ctx, call); c.sent && (e != nil || r.IsError) {
				t.Fatal(e, r)
			}
			s.Close()
			cancel()
			<-done
			if (posts.n == 1) != c.sent || posts.n > 1 || asks != c.asks || dialogs != c.dialogs {
				t.Fatalf("posts %d, asks %d, dialogs %d", posts.n, asks, dialogs)
			}
		})
	}
}

func TestApprovalIsSingleUseAndExact(t *testing.T) {
	p := &approvals{pending: map[string]question{"one": {shown: "Send\nhello", at: time.Now()}}}
	answer := func(key string) bool {
		s, c := mcp.NewServer(&mcp.Implementation{Name: "s"}, nil), mcp.NewClient(&mcp.Implementation{Name: "c"}, &mcp.ClientOptions{
			ElicitationHandler: func(context.Context, *mcp.ElicitRequest) (*mcp.ElicitResult, error) { return nil, nil },
		})
		near, far := mcp.NewInMemoryTransports()
		ss, e := s.Connect(context.Background(), far, nil)
		if e != nil {
			t.Fatal(e)
		}
		cs, e := c.Connect(context.Background(), near, &mcp.ClientSessionOptions{ProtocolVersion: "2025-11-25"})
		if e != nil {
			t.Fatal(e)
		}
		defer cs.Close()
		r := &mcp.CallToolRequest{Session: ss, Params: &mcp.CallToolParamsRaw{InputResponses: mcp.InputResponseMap{
			key: &mcp.ElicitResult{Action: "accept", Content: map[string]any{"decision": "Send"}},
		}}}
		return p.ask(r, nil, &mcp.CallToolResult{})("Send", "hello")
	}
	if answer("unknown") || !answer("one") || answer("one") {
		t.Fatal("unknown or repeated answer accepted")
	}
	p.pending["two"] = question{shown: "Send\nother text", at: time.Now()}
	if answer("two") {
		t.Fatal("answer for other text accepted")
	}
	p.pending["three"] = question{shown: "Send\nhello", at: time.Now().Add(-answerTime - time.Second)}
	if answer("three") {
		t.Fatal("old answer accepted")
	}
}

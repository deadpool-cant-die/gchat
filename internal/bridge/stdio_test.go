package bridge

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/justn-hyeok/gchat/internal/app"
	"github.com/justn-hyeok/gchat/internal/device"
	"github.com/justn-hyeok/gchat/internal/store"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type fakeChat struct{}

func (fakeChat) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Method == "POST" && r.URL.Path == "/v1/spaces/A/messages" {
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(bytes.NewReader(store.Encode(app.Object{"name": "spaces/A/messages/sent"})))}, nil
	}
	if r.Method != "GET" || r.URL.Path != "/v1/spaces/A/messages" {
		return nil, io.ErrUnexpectedEOF
	}
	msg := app.Object{"name": "spaces/A/messages/one", "createTime": time.Now().UTC().Format(time.RFC3339Nano), "text": "password: " + r.Method + "private"}
	data := store.Encode(app.Object{"messages": []app.Object{msg}})
	return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(bytes.NewReader(data))}, nil
}

func TestStdioPeer(t *testing.T) {
	if os.Getenv("GCHAT_TEST_PEER") != "1" {
		t.Skip("subprocess only")
	}
	a := app.New(os.Getenv("HOME"), "")
	store.Save(a.Client.Token, app.Object{"access_token": t.Name(), "expires_at": time.Now().Add(time.Hour).Unix()})
	a.Client.Transport = fakeChat{}
	a.Run = func(time.Duration, string, string, ...string) device.Result { return device.Result{Out: "Send"} }
	if Run(context.Background(), a, &mcp.StdioTransport{}) != nil {
		os.Exit(1)
	}
	os.Exit(0)
}

func TestIndependentStdioClient(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, "profile")
	store.Save(filepath.Join(dir, "targets.json"), app.Object{"room": "spaces/A"})
	exe, e := os.Executable()
	if e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "python3", "../../scripts/client.py", exe, "-test.run=^TestStdioPeer$")
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home, "GCHAT_CONFIG_DIR=" + dir, "GCHAT_TEST_PEER=1"}
	if out, e := cmd.CombinedOutput(); e != nil {
		t.Fatalf("stdio client %v: %s", e, out)
	}
}

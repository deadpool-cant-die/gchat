package app

import (
	"bytes"
	"context"
	"encoding/base64"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/justn-hyeok/gchat/internal/device"
	"github.com/justn-hyeok/gchat/internal/store"
)

func sensitiveText(t *testing.T) string { return "password: " + t.Name() }

type transport func(*http.Request) (int, Object)

func (f transport) RoundTrip(req *http.Request) (*http.Response, error) {
	code, body := f(req)
	return &http.Response{StatusCode: code, Body: io.NopCloser(bytes.NewReader(store.Encode(body))), Header: http.Header{}}, nil
}

// named answers the room name lookup that approvals make, and passes on everything else.
func named(f transport) transport {
	return func(r *http.Request) (int, Object) {
		if r.Method == "GET" && (r.URL.Path == "/v1/spaces/A" || r.URL.Path == "/v1/spaces/B") {
			return 200, Object{"displayName": "Real room"}
		}
		return f(r)
	}
}

func fixture(t *testing.T) *App {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("GCHAT_CONFIG_DIR", "")
	for _, v := range []string{"TOKEN", "CLIENT_SECRET", "DRAFTS_DIR", "FOOTER", "FOOTER_VIP", "MY_EMAIL", "WATCH", "WATCH_NOTIFY_CMD", "TZ"} {
		t.Setenv("GCHAT_"+v, "")
	}
	a := New(home, "")
	a.Run = func(time.Duration, string, string, ...string) device.Result { return device.Result{Code: -1} }
	a.Client.Transport = named(func(*http.Request) (int, Object) { t.Error("unexpected request"); return 500, Object{} })
	store.Save(a.Client.Token, Object{"access_token": t.Name(), "expires_at": now() + 3600, "id_token": "." + base64.RawURLEncoding.EncodeToString(store.Encode(Object{"sub": "self"})) + "."})
	store.Save(a.path("targets.json"), Object{"room": "spaces/A"})
	return a
}

func denied(t *testing.T, fn func()) {
	t.Helper()
	if attempt(fn) == nil {
		t.Fatal("operation allowed")
	}
}

func TestSetupIsolation(t *testing.T) {
	a := fixture(t)
	legacy := filepath.Join(a.Home, ".config", "gchat")
	sentinel := []byte("preserve")
	for _, f := range []string{".env", "client_secret.json", "targets.json", "token.json"} {
		store.Write(filepath.Join(legacy, f), sentinel)
	}
	store.Write(a.path(".env"), sentinel)
	a.setup("")
	a.setup("")
	for _, f := range []string{".env", "client_secret.json", "targets.json", "token.json"} {
		if !bytes.Equal(store.Read(filepath.Join(legacy, f)), sentinel) {
			t.Fatal("legacy profile changed")
		}
	}
	if !bytes.Equal(store.Read(a.path(".env")), sentinel) || a.room("room") != "spaces/A" {
		t.Fatal("setup overwrote existing profile")
	}
	t.Setenv("GCHAT_CONFIG_DIR", filepath.Join(a.Home, "other"))
	t.Setenv("GCHAT_FOOTER", "environment")
	b := New(a.Home, "")
	store.Write(b.path(".env"), []byte("GCHAT_FOOTER=file\nGCHAT_LOGIN_HINT='test'"))
	b = New(a.Home, "")
	if b.Login != "test" || b.Footer != "environment" || a.Dir == b.Dir {
		t.Fatal("environment precedence")
	}
}

func TestDraftSafety(t *testing.T) {
	a := fixture(t)
	a.Footer = "footer"
	d := a.CreateDraft(DraftInput{Target: "room", Text: "hello"})
	if d.Text != "hello\n\nfooter" || a.Preview(d.ID) != d {
		t.Fatal("preview mismatch")
	}
	if a.CreateDraft(DraftInput{Target: "room", Text: "hello", NoFooter: true}).Text != "hello" {
		t.Fatal("footer")
	}
	a.Execute([]string{"send", d.ID})
	denied(t, func() { a.Execute([]string{"send", d.ID, "--go"}) })
	denied(t, func() { a.Execute([]string{"send", d.ID, "--approval", "anything", "--go"}) })
	denied(t, func() { a.CreateDraft(DraftInput{Target: "room", Text: "password: " + t.Name()}) })
	denied(t, func() { a.Preview("../token") })
	denied(t, func() { a.CreateDraft(DraftInput{Target: "room", Files: []string{a.Client.Token}}) })
	store.Save(a.path("targets.json"), Object{"room": "spaces/B"})
	denied(t, func() { a.Execute([]string{"send", d.ID, "--go"}) })
}

func approve(_ time.Duration, _ string, name string, _ ...string) device.Result {
	if name == "/bin/ps" {
		return device.Result{}
	}
	return device.Result{Out: "Send"}
}

func TestConfirmedSendAndUnknownOutcome(t *testing.T) {
	for _, code := range []int{200, 503} {
		a := fixture(t)
		a.Run = approve
		d := a.CreateDraft(DraftInput{Target: "room", Text: "hello"})
		calls := 0
		a.Client.Transport = named(func(r *http.Request) (int, Object) {
			calls++
			if r.Method != "POST" || r.URL.Path != "/v1/spaces/A/messages" {
				t.Fatal("destination")
			}
			return code, Object{"name": "spaces/A/messages/one"}
		})
		send := func() { a.Execute([]string{"send", d.ID, "--go"}) }
		if code == 200 {
			send()
		} else {
			denied(t, send)
		}
		denied(t, send)
		if calls != 1 {
			t.Fatal("duplicate send")
		}
	}
}

func TestSendOutcomes(t *testing.T) {
	for _, c := range []struct {
		name, hash, want string
		code, calls      int
		run              device.Runner
	}{
		{"approved", "", "sent", 200, 1, approve},
		{"declined", "", "not_sent", 200, 0, nil},
		{"wrong hash", "0", "not_sent", 200, 0, approve},
		{"rejected", "", "not_sent", 403, 1, approve},
		{"uncertain", "", "unknown", 503, 1, approve},
	} {
		t.Run(c.name, func(t *testing.T) {
			a := fixture(t)
			if c.run != nil {
				a.Run = c.run
			}
			calls := 0
			a.Client.Transport = named(func(*http.Request) (int, Object) {
				calls++
				return c.code, Object{"name": "spaces/A/messages/one"}
			})
			d := a.CreateDraft(DraftInput{Target: "room", Text: "hello"})
			if got := a.Send(d.ID, first(c.hash, d.Hash)); got.Status != c.want || calls != c.calls {
				t.Fatalf("%+v after %d calls", got, calls)
			}
			if c.want != "not_sent" && (a.Send(d.ID, d.Hash).Status != c.want || calls != c.calls) {
				t.Fatal("second send changed the outcome")
			}
		})
	}
}

func TestSendCancelledDuringDialog(t *testing.T) {
	a := fixture(t)
	d := a.CreateDraft(DraftInput{Target: "room", Text: "hello"})
	ctx, cancel := context.WithCancel(context.Background())
	a.Run = func(d time.Duration, in, cmd string, args ...string) device.Result {
		cancel()
		return approve(d, in, cmd, args...)
	}
	if got := a.Scoped(ctx).Send(d.ID, d.Hash); got.Status != "not_sent" {
		t.Fatalf("%+v", got)
	}
}

func TestAttachmentMutation(t *testing.T) {
	a := fixture(t)
	p := filepath.Join(a.Home, "sample.txt")
	store.Write(p, []byte("before"))
	d := a.CreateDraft(DraftInput{Target: "room", Files: []string{p}})
	if bytes.Contains(store.Encode(d), []byte(p)) {
		t.Fatal("path leaked")
	}
	store.Write(p, []byte("after"))
	a.Run = approve
	denied(t, func() { a.Execute([]string{"send", d.ID, "--go"}) })
}

func msg(id string, at time.Time, text string) Object {
	return Object{"name": "spaces/A/messages/" + id, "createTime": at.UTC().Format(time.RFC3339Nano), "text": text, "sender": Object{"name": "users/peer"}}
}

func TestPollEqualTimeRetryRedaction(t *testing.T) {
	a := fixture(t)
	at := time.Now().UTC()
	c := Cursor{At: at.Add(-time.Second)}
	fail := true
	late := false
	a.Client.Transport = transport(func(r *http.Request) (int, Object) {
		if r.URL.Query().Get("pageToken") == "" {
			return 200, Object{"messages": []Object{msg("a", at, sensitiveText(t))}, "nextPageToken": "next"}
		}
		if fail {
			return 503, Object{}
		}
		page := []Object{msg("a", at, sensitiveText(t)), msg("b", at, "hello")}
		if late {
			page = append(page, msg("c", at, "late"))
		}
		return 200, Object{"messages": page}
	})
	batch, next, e := a.Poll(context.Background(), "spaces/A", c)
	if e == nil || len(batch) != 0 || !next.At.Equal(c.At) {
		t.Fatal("partial page committed")
	}
	fail = false
	batch, next, e = a.Poll(context.Background(), "spaces/A", next)
	if e != nil || len(batch) != 2 || strings.Contains(string(store.Encode(batch)), t.Name()) {
		t.Fatal("page merge or masking")
	}
	late = true
	batch, next, e = a.Poll(context.Background(), "spaces/A", next)
	if e != nil || len(batch) != 1 || batch[0].Text != "late" {
		t.Fatal("equal-time retry")
	}
	batch, _, e = a.Poll(context.Background(), "spaces/A", next)
	if e != nil || len(batch) != 0 {
		t.Fatal("duplicate")
	}
}

func TestCancelDuringRequest(t *testing.T) {
	a := fixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a.Client.Transport = transport(func(r *http.Request) (int, Object) { cancel(); <-r.Context().Done(); return 503, nil })
	if _, _, e := a.Poll(ctx, "spaces/A", Cursor{At: time.Now()}); e == nil {
		t.Fatal("ignored cancellation")
	}
}

func TestWatchIsolationAndPause(t *testing.T) {
	a := fixture(t)
	store.Save(a.path("targets.json"), Object{"one": "spaces/A", "two": "spaces/A", "bad": "spaces/B"})
	at := time.Now()
	a.patch(Object{"watch": true, "watchStart": iso(at.Add(-60 * time.Second))})
	var notifications atomic.Int32
	a.Hook = "/mock"
	a.Run = func(_ time.Duration, in, name string, _ ...string) device.Result {
		if name != "/mock" || strings.Contains(in, "peer") {
			t.Error("unsafe notification")
		}
		notifications.Add(1)
		return device.Result{}
	}
	a.Client.Transport = transport(func(r *http.Request) (int, Object) {
		if strings.Contains(r.URL.Path, "spaces/B") {
			return 503, nil
		}
		return 200, Object{"messages": []Object{msg("one", at, "talk to a human"), msg("two", at, "peer")}}
	})
	denied(t, func() { a.tick(at) })
	denied(t, func() { a.tick(at) })
	if notifications.Load() != 1 || a.state()["autopause:spaces/A"] == nil {
		t.Fatal("duplicate notification or missing pause")
	}
	a.Execute([]string{"pause", "clear", "two"})
	if a.state()["autopause:spaces/A"] != nil {
		t.Fatal("pause not cleared")
	}
	a.reserveAuto("spaces/A")
	a.reserveAuto("spaces/A")
	denied(t, func() { a.reserveAuto("spaces/A") })
}

func TestReminder(t *testing.T) {
	for _, mode := range []string{"reply", "reaction", "pending"} {
		t.Run(mode, func(t *testing.T) {
			a := fixture(t)
			at := time.Now()
			a.patch(Object{"watch": true, "watchStart": iso(at.Add(-60 * time.Second))})
			a.Hook = "/mock"
			calls := 0
			a.Run = func(time.Duration, string, string, ...string) device.Result { calls++; return device.Result{} }
			reply := false
			a.Client.Transport = transport(func(r *http.Request) (int, Object) {
				m := msg("a", at, "hello")
				switch r.URL.Path {
				case "/v1/spaces/A/messages/a":
					if mode == "reaction" {
						m["emojiReactionSummaries"] = []Object{{}}
					}
					return 200, m
				case "/v1/spaces/A/messages/a/reactions":
					return 200, Object{"reactions": []Object{{"user": Object{"name": "users/self"}}}}
				}
				ms := []Object{m}
				if reply {
					r := msg("b", at.Add(60*time.Second), "reply")
					r["sender"] = Object{"name": "users/self"}
					ms = append(ms, r)
				}
				return 200, Object{"messages": ms}
			})
			a.tick(at)
			reply = mode == "reply"
			a.tick(at.Add(179 * time.Second))
			if calls != 1 {
				t.Fatal("early reminder")
			}
			a.tick(at.Add(180 * time.Second))
			a.tick(at.Add(240 * time.Second))
			want := 1
			if mode == "pending" {
				want++
			}
			if calls != want {
				t.Fatalf("notifications %d", calls)
			}
		})
	}
}

func TestConcurrentDrafts(t *testing.T) {
	a := fixture(t)
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() { defer wg.Done(); a.CreateDraft(DraftInput{Target: "room", Text: "hello"}) }()
	}
	wg.Wait()
	if len(a.DraftList()) != 8 {
		t.Fatal("lost drafts")
	}
}

func TestNoFileDisclosure(t *testing.T) {
	a := fixture(t)
	denied(t, func() { a.Execute([]string{"draft", "room", "--file", a.Client.Token}) })
	denied(t, func() { a.Execute([]string{"draft", "room", "--attach-only", "--attach", a.Client.Token}) })
	denied(t, func() { a.Execute([]string{"draft", "room", "--text", "hello", "--auto"}) })
	if len(a.DraftList()) != 0 {
		t.Fatal("blocked content persisted")
	}
}

func TestReplyCheckAndRetarget(t *testing.T) {
	a := fixture(t)
	store.Write(a.path("auto.txt"), []byte("room"))
	a.Client.Transport = transport(func(r *http.Request) (int, Object) {
		if r.Method != "GET" {
			t.Fatal("changed target was used")
		}
		return 200, Object{"spaceType": "DIRECT_MESSAGE"}
	})
	d := a.CreateDraft(DraftInput{Target: "room", Text: "hello", Auto: true})
	a.Run = func(d time.Duration, in, cmd string, args ...string) device.Result {
		if cmd != "/bin/ps" {
			store.Save(a.path("targets.json"), Object{"room": "spaces/B"})
		}
		return approve(d, in, cmd, args...)
	}
	denied(t, func() { a.Execute([]string{"send", d.ID, "--go"}) })
}

func TestReadMasking(t *testing.T) {
	a := fixture(t)
	a.Client.Transport = transport(func(r *http.Request) (int, Object) {
		value := "password: " + t.Name()
		m := msg("a", time.Now(), value)
		m["attachment"] = []Object{{"contentName": value, "contentType": "text/plain", "attachmentDataRef": Object{"resourceName": t.Name()}}}
		m["quotedMessageMetadata"] = Object{"quotedMessageSnapshot": Object{"text": value}}
		m["sender"] = Object{"displayName": value}
		return 200, Object{"messages": []Object{m}}
	})
	if strings.Contains(string(store.Encode(a.Read("room", "", "", 20))), t.Name()) {
		t.Fatal("metadata exposed")
	}
}

func TestStreamRetriesAndStops(t *testing.T) {
	a := fixture(t)
	at := time.Now()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	count := 0
	a.Client.Transport = transport(func(r *http.Request) (int, Object) {
		count++
		switch count {
		case 1:
			return http.StatusServiceUnavailable, nil
		case 2:
			return 200, Object{"messages": []Object{msg("a", at, sensitiveText(t)), msg("a", at, "repeat")}}
		default:
			cancel()
			return 503, nil
		}
	})
	out := new(bytes.Buffer)
	a.stream(ctx, "spaces/A", Cursor{At: at}, time.Millisecond, false, out)
	if count != 3 || bytes.Count(out.Bytes(), []byte("\n")) != 1 || strings.Contains(out.String(), t.Name()) || !strings.Contains(out.String(), "messages/a") {
		t.Fatal("JSONL retry or cancellation failed")
	}
}

func TestAliasCannotBypassVIP(t *testing.T) {
	a := fixture(t)
	store.Save(a.path("targets.json"), Object{"one": "spaces/A", "two": "spaces/A"})
	store.Write(a.path("vip.txt"), []byte("one"))
	store.Write(a.path("auto.txt"), []byte("two"))
	denied(t, func() { a.checkAuto("two", "spaces/A") })
}

func TestLaunchSchedule(t *testing.T) {
	a := fixture(t)
	denied(t, func() { a.watch("on") })
	a.Watch = true
	a.Run = func(time.Duration, string, string, ...string) device.Result { return device.Result{} }
	a.watch("on")
	if a.state()["watch"] != true {
		t.Fatal("watch off")
	}
	a.watch("off")
	if a.state()["watch"] != false {
		t.Fatal("watch on")
	}
}

func TestRemoteIgnoresMaskingExceptions(t *testing.T) {
	home := t.TempDir()
	t.Setenv("GCHAT_CONFIG_DIR", filepath.Join(home, "profile"))
	if New(home, "").Allow == "" {
		t.Fatal("local exceptions missing")
	}
	t.Setenv("GCHAT_REMOTE", "1")
	if New(home, "").Allow != "" {
		t.Fatal("exceptions apply remotely")
	}
}

func TestLongKoreanEditCanBeReviewed(t *testing.T) {
	a := fixture(t)
	old, text := strings.Repeat("가", 4000), strings.Repeat("나", 4000)
	a.Ask = func(_, msg string) bool { return strings.Contains(msg, old) && strings.Contains(msg, text) }
	a.confirm("Edit", "room", text, nil, old)
	denied(t, func() { a.confirm("Edit", "room", strings.Repeat("가", 12001), nil) })
}

func TestRoomNameFallsBackToSavedName(t *testing.T) {
	a := fixture(t)
	a.Client.Transport = transport(func(r *http.Request) (int, Object) {
		if strings.HasSuffix(r.URL.Path, "/members") {
			return 200, Object{"memberships": []Object{{"member": Object{"name": "users/peer", "type": "HUMAN"}}}}
		}
		return 200, Object{"name": "spaces/A", "spaceType": "DIRECT_MESSAGE"}
	})
	if got := a.RoomName("spaces/A"); !strings.Contains(got, "unknown") {
		t.Fatal(got)
	}
	store.Save(a.path("names.json"), Object{"spaces/A": "Robin"})
	if got := a.RoomName("spaces/A"); got != "Robin" {
		t.Fatal(got)
	}
}

func TestOddMessageDoesNotBlockRoom(t *testing.T) {
	a := fixture(t)
	at := time.Now().UTC()
	a.Client.Transport = transport(func(*http.Request) (int, Object) {
		return 200, Object{"messages": []Object{msg("odd", at, strings.Repeat("\n", 30000)), msg("next", at.Add(time.Second), "hello")}}
	})
	batch, next, e := a.Poll(context.Background(), "spaces/A", Cursor{At: at.Add(-time.Minute)})
	if e != nil || len(batch) != 2 || batch[1].Text != "hello" || !next.At.After(at) {
		t.Fatal(e, len(batch), next.At)
	}
}

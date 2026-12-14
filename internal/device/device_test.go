package device

import (
	"strings"
	"testing"
	"time"
)

func TestConfirmationFailsClosed(t *testing.T) {
	for _, result := range []Result{{Code: 1}, {Code: -1}, {Code: 1, Out: "Send"}} {
		r := Runner(func(time.Duration, string, string, ...string) Result { return result })
		if r.Confirm("Send", "sample") {
			t.Fatal("accepted failed dialog")
		}
	}
}

func TestProfilePlist(t *testing.T) {
	p := string(Plist("test", "/bin/gchat", "/test/a&b"))
	if !strings.Contains(p, "GCHAT_CONFIG_DIR") || !strings.Contains(p, "a&amp;b") || !strings.Contains(p, "<integer>60</integer>") {
		t.Fatal("watch profile missing")
	}
}

package filter

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestMaskFamilies(t *testing.T) {
	sample := strings.Repeat("Ab9", 14)
	for _, pair := range [][2]string{
		{"password: ", sample}, {"Bearer ", sample}, {"https://example.org/?key=", sample},
		{"code ", strings.Repeat("1", 6)}, {"API_KEY=", sample}, {"", "gh" + "p_" + sample}, {"", "sk" + "-" + sample},
	} {
		s, h := Allow("").Redact(pair[0] + pair[1])
		if len(h) == 0 || strings.Contains(s, pair[1]) {
			t.Errorf("missed case %d", len(pair[0]))
		}
	}
}

func TestLocalException(t *testing.T) {
	a := Allow(filepath.Join(t.TempDir(), "allow"))
	input := "password: " + t.Name()
	_, h := a.Redact(input)
	a.Add(h[0])
	if out, _ := a.Redact(input); out != input {
		t.Fatal("exception ignored")
	}
	if out, _ := Allow("").Redact(input); out == input {
		t.Fatal("unscoped exception")
	}
}

func TestUncheckableTextIsMaskedWhole(t *testing.T) {
	text := "password: hunter2" + strings.Repeat("\n", 30000)
	out, hits := Allow("").Redact(text)
	if strings.Contains(out, "hunter2") || !strings.HasPrefix(out, Prefix) || len(hits) == 0 {
		t.Fatalf("%.80q %d", out, len(hits))
	}
	if out := PII(strings.Repeat("1.", 30000) + "@"); out != "(가림)" {
		t.Fatalf("%.80q", out)
	}
}

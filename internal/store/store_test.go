package store

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestUpdate(t *testing.T) {
	p := filepath.Join(t.TempDir(), "state.json")
	Write(p, []byte(`{"z":1,"a":2}`))
	Update(p, func(m Object, _ []string) { m["b"] = 3 })
	_, k := Ordered(p)
	if k[0] != "z" || k[1] != "a" || k[2] != "b" {
		t.Error("order")
	}
	info, _ := os.Stat(p)
	if info.Mode().Perm() != 0600 {
		t.Error("mode")
	}
	original := Read(p)
	func() {
		defer func() { recover() }()
		Update(p, func(m Object, _ []string) { delete(m, "a"); panic("stop") })
	}()
	if !bytes.Equal(original, Read(p)) {
		t.Error("failed update committed")
	}
}

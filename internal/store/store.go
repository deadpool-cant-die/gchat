package store

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"syscall"
)

type Object = map[string]any

func Must(err error) {
	if err != nil {
		panic(err)
	}
}

func Exists(p string) bool {
	_, e := os.Stat(p)
	if os.IsNotExist(e) {
		return false
	}
	Must(e)
	return true
}

func Read(p string) []byte { b, e := os.ReadFile(p); Must(e); return b }

func Load(p string) Object {
	v := Object{}
	if Exists(p) {
		Must(json.Unmarshal(Read(p), &v))
		if v == nil {
			panic(errors.New("invalid object"))
		}
	}
	return v
}

func Encode(x any) []byte {
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	e.SetIndent("", " ")
	Must(e.Encode(x))
	return bytes.TrimSuffix(b.Bytes(), []byte("\n"))
}

func Save(p string, x any) { Write(p, Encode(x)) }

func Write(p string, b []byte) {
	dir := filepath.Dir(p)
	Must(os.MkdirAll(dir, 0700))
	f, e := os.CreateTemp(dir, "."+filepath.Base(p)+".")
	Must(e)
	defer os.Remove(f.Name())
	defer f.Close()
	_, e = f.Write(b)
	Must(e)
	Must(f.Sync())
	Must(f.Close())
	Must(os.Rename(f.Name(), p))
}

func Lock(p string, nonblock bool) func() {
	Must(os.MkdirAll(filepath.Dir(p), 0700))
	f, e := os.OpenFile(p, os.O_CREATE|os.O_RDWR, 0600)
	Must(e)
	op := syscall.LOCK_EX
	if nonblock {
		op |= syscall.LOCK_NB
	}
	e = syscall.Flock(int(f.Fd()), op)
	if e != nil {
		f.Close()
		if nonblock && errors.Is(e, syscall.EWOULDBLOCK) {
			return nil
		}
		Must(e)
	}
	return func() { f.Close() }
}

// Preserve insertion order for alias precedence.
func Ordered(p string) (Object, []string) {
	if !Exists(p) {
		return Object{}, nil
	}
	d := json.NewDecoder(bytes.NewReader(Read(p)))
	start, e := d.Token()
	Must(e)
	if start != json.Delim('{') {
		panic(fmt.Errorf("invalid object"))
	}
	m := Object{}
	keys := []string{}
	for d.More() {
		k, e := d.Token()
		Must(e)
		key := k.(string)
		var v any
		Must(d.Decode(&v))
		if _, ok := m[key]; !ok {
			keys = append(keys, key)
		}
		m[key] = v
	}
	_, e = d.Token()
	Must(e)
	if d.More() {
		panic(fmt.Errorf("trailing data"))
	}
	return m, keys
}

func Update(p string, fn func(Object, []string)) {
	defer Lock(p+".lock", false)()
	m, keys := Ordered(p)
	fn(m, keys)
	seen := map[string]bool{}
	for _, k := range keys {
		seen[k] = true
	}
	extra := []string{}
	for k := range m {
		if !seen[k] {
			extra = append(extra, k)
		}
	}
	sort.Strings(extra)
	var b bytes.Buffer
	b.WriteByte('{')
	for _, k := range append(keys, extra...) {
		if v, ok := m[k]; ok {
			if b.Len() > 1 {
				b.WriteByte(',')
			}
			b.WriteString("\n ")
			b.Write(Encode(k))
			b.WriteString(": ")
			b.Write(Encode(v))
		}
	}
	b.WriteString("\n}")
	Write(p, b.Bytes())
}

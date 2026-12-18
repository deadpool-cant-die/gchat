package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/justn-hyeok/gchat/internal/chat"
	"github.com/justn-hyeok/gchat/internal/device"
	"github.com/justn-hyeok/gchat/internal/filter"
	"github.com/justn-hyeok/gchat/internal/store"
)

type Object = store.Object
type Query = map[string]string

const Version = "0.1.0"

type Config struct {
	Login, Domain, SelfRoom, Download, Footer, VIPFooter, Warn, Email, Hook string
	Watch, NoBrowser                                                        bool
	Location                                                                *time.Location
}
type App struct {
	Config
	Home, Dir, Exe, Drafts string
	Client                 *chat.Client
	Run                    device.Runner
	Allow                  filter.Allow
	// Ask replaces the desktop dialog when the caller can reach the user another way.
	Ask func(action, msg string) bool
}

func (a *App) path(name string) string { return filepath.Join(a.Dir, name) }

func (a *App) expand(s string) string {
	if strings.HasPrefix(s, "~/") {
		return a.Home + s[1:]
	}
	return s
}

func str(m Object, k string) string { v, _ := m[k].(string); return v }

func obj(m Object, k string) Object { v, _ := m[k].(Object); return v }

func list(m Object, k string) []any {
	if m[k] == nil {
		return []any{}
	}
	return m[k].([]any)
}

func rows(m Object, k string) []Object {
	out := []Object{}
	for _, v := range list(m, k) {
		out = append(out, v.(Object))
	}
	return out
}

func number(m Object, k string) float64 {
	if m[k] == nil {
		return 0
	}
	return m[k].(float64)
}

func has(m Object, k string) bool { _, ok := m[k]; return ok }

func first(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func cut(s string, n int) string { r := []rune(s); return string(r[:min(n, len(r))]) }

func now() float64 { return float64(time.Now().UnixMicro()) / 1e6 }

func iso(t time.Time) string { return t.Format("2006-01-02T15:04:05.000000-07:00") }

func stamp() string { return iso(time.Now()) }

func jsonOut(x any) { e := json.NewEncoder(os.Stdout); e.SetEscapeHTML(false); store.Must(e.Encode(x)) }

func (a *App) state() Object { return store.Load(a.path("state.json")) }

func (a *App) update(fn func(Object, []string)) { store.Update(a.path("state.json"), fn) }

func (a *App) patch(m Object) {
	a.update(func(st Object, _ []string) {
		for k, v := range m {
			st[k] = v
		}
	})
}

func (a *App) get(path string, q Query) Object { return a.Client.API("GET", path, nil, q) }

func (a *App) masked(text string) string { s, _ := a.Allow.Redact(text); return s }

type problem string

func die(format string, args ...any) { panic(problem(fmt.Sprintf(format, args...))) }

func describe(e any) string {
	switch x := e.(type) {
	case problem:
		return string(x)
	case chat.Failure:
		return x.Message
	case *os.PathError:
		return x.Op + " 실패: " + x.Err.Error()
	case *json.SyntaxError:
		return "JSON 형식 오류"
	}
	return "작업 실패 (입력·설정·응답 확인 필요)"
}

// Keep raw library errors (possibly containing URLs or input) inside the CLI boundary.
func attempt(fn func()) (failure any) {
	defer func() { failure = recover() }()
	fn()
	return nil
}

func status(e any) int {
	if v, ok := e.(chat.Failure); ok {
		return v.Status
	}
	return 0
}

func parallel[T any](xs []T, fn func(int, T)) []any {
	failures := make([]any, len(xs))
	jobs := make(chan int)
	var wg sync.WaitGroup
	for range min(4, len(xs)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range jobs {
				failures[i] = attempt(func() { fn(i, xs[i]) })
			}
		}()
	}
	for i := range xs {
		jobs <- i
	}
	close(jobs)
	wg.Wait()
	return failures
}

func checkAll(es []any) {
	for _, e := range es {
		if e != nil {
			panic(e)
		}
	}
}

type Args struct {
	Cmd   string
	Pos   []string
	Flags map[string][]string
}

func (a Args) pos(i int) string {
	if i >= len(a.Pos) {
		return ""
	}
	return a.Pos[i]
}

func (a Args) has(k string) bool { return len(a.Flags[k]) > 0 }

func (a Args) val(k string) string {
	if !a.has(k) {
		return ""
	}
	return a.Flags[k][len(a.Flags[k])-1]
}

func (a Args) num(k string, d int) int {
	if !a.has(k) {
		return d
	}
	n, e := strconv.Atoi(a.val(k))
	if e != nil {
		usage(a.Cmd)
	}
	return n
}

type spec struct {
	min, max       int
	flags, choices string
}

var specs = map[string]spec{
	"setup":           {0, 0, "client= no-login relogin", ""},
	"config":          {},
	"drafts":          {},
	"version":         {},
	"events":          {1, 1, "since= interval= once", ""},
	"auth":            {},
	"make-test-space": {0, 0, "go", ""},
	"target":          {1, 3, "force", "list add remove find-dm add-auto"},
	"draft":           {1, 1, "text= file= attach-only attach= from-user no-footer auto", ""},
	"show":            {1, 1, "", ""},
	"send":            {1, 1, "hash= go", ""},
	"read":            {1, 1, "since= before= json limit=", ""},
	"attach-save":     {1, 1, "i= dir=", ""},
	"attach-open":     {1, 1, "i=", ""},
	"emoji-open":      {1, 1, "", ""},
	"emoji-dict":      {0, 0, "days= max= who= images=", ""},
	"reveal":          {1, 1, "hit= remember", ""},
	"pause":           {1, 2, "", "list clear"},
	"allow":           {1, 2, "", "list remove clear"},
	"spaces":          {0, 0, "json", ""},
	"new":             {1, 1, "from=", ""},
	"edit":            {1, 1, "text= go", ""},
	"delete":          {1, 1, "go", ""},
	"watch":           {1, 1, "", "on off status tick"},
}
var invalid = errors.New("usage")

func usage(cmd string) {
	if _, ok := specs[cmd]; !ok {
		cmd = ""
	}
	fmt.Fprintln(os.Stderr, "Usage: gchat", cmd, "--help")
	panic(invalid)
}

func (a *App) help(cmd string) {
	if cmd == "" {
		fmt.Println("gchat <command> [options]  ·  gchat <command> --help\nWrites require --go and an interactive desktop confirmation.")
		keys := []string{}
		for k := range specs {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for _, k := range keys {
			a.help(k)
		}
		return
	}
	s := specs[cmd]
	fmt.Print("gchat ", cmd)
	if s.choices != "" {
		fmt.Print(" ", strings.ReplaceAll(s.choices, " ", "|"))
	} else if s.min > 0 {
		fmt.Print(" <argument>")
	}
	for _, f := range strings.Fields(s.flags) {
		fmt.Print(" --", strings.ReplaceAll(f, "=", " VALUE"))
	}
	fmt.Println()
}

func (a *App) parse(argv []string) Args {
	if len(argv) == 0 {
		usage("")
	}
	cmd := argv[0]
	if cmd == "--version" {
		cmd = "version"
	}
	if cmd == "--help" || cmd == "-h" {
		a.help("")
		return Args{}
	}
	s, ok := specs[cmd]
	if !ok {
		usage("")
	}
	x := Args{Cmd: cmd, Flags: map[string][]string{}}
	flags := strings.Fields(s.flags)
	end := false
	for i := 1; i < len(argv); i++ {
		v := argv[i]
		if !end && v == "--" {
			end = true
			continue
		}
		if !end && (v == "-h" || v == "--help") {
			a.help(cmd)
			return Args{}
		}
		if end || !strings.HasPrefix(v, "-") || v == "-" {
			x.Pos = append(x.Pos, v)
			continue
		}
		if !strings.HasPrefix(v, "--") {
			usage(cmd)
		}
		k, value, eq := strings.Cut(v[2:], "=")
		if slices.Contains(flags, k+"=") {
			if !eq {
				i++
				if i >= len(argv) || strings.HasPrefix(argv[i], "--") || argv[i] == "-h" {
					usage(cmd)
				}
				value = argv[i]
			}
		} else if eq || !slices.Contains(flags, k) {
			usage(cmd)
		}
		x.Flags[k] = append(x.Flags[k], value)
	}
	if len(x.Pos) < s.min || len(x.Pos) > s.max || s.choices != "" && !slices.Contains(strings.Fields(s.choices), x.pos(0)) {
		usage(cmd)
	}
	for _, f := range strings.Fields(map[string]string{"new": "from", "edit": "text"}[cmd]) {
		if !x.has(f) {
			usage(cmd)
		}
	}
	if cmd == "draft" {
		if x.has("auto") && x.has("from-user") {
			usage(cmd)
		}
		n := 0
		for _, f := range []string{"text", "file", "attach-only"} {
			if x.has(f) {
				n++
			}
		}
		if n != 1 {
			usage(cmd)
		}
	}
	for _, k := range []string{"limit", "i", "hit", "max", "days", "who", "images"} {
		n := x.num(k, 0)
		if x.has(k) && ((k == "limit" || k == "max") && n <= 0 || (k == "days" || k == "who" || k == "images") && n < 0) {
			usage(cmd)
		}
	}
	return x
}

func (a *App) write(x Args, out io.Writer) {
	if x.Cmd != "send" {
		a.change(x, out)
		return
	}
	hash := x.val("hash")
	if !x.has("hash") {
		hash = str(store.Load(a.draftPath(x.pos(0))), "hash")
	}
	a.deliver(x.pos(0), hash, x.has("go"), out)
}

// Write runs send, edit or delete without touching stdout. It returns the CLI exit code and error text.
func (a *App) Write(argv []string, out io.Writer) (int, string) {
	switch e := attempt(func() { a.write(a.parse(argv), out) }); e {
	case nil:
		return 0, ""
	case invalid:
		return 2, "Invalid arguments"
	default:
		return 1, describe(e)
	}
}

func (a *App) Execute(argv []string) {
	x := a.parse(argv)
	switch x.Cmd {
	case "":
		return
	case "version":
		fmt.Println(Version)
	case "setup":
		if x.has("no-login") && x.has("relogin") {
			usage("setup")
		}
		a.setup(x.val("client"))
		if x.has("relogin") {
			a.authenticate()
		}
	case "config":
		a.config()
	case "drafts":
		jsonOut(a.DraftList())
	case "events":
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
		defer stop()
		a.events(ctx, x)
	case "auth":
		a.authenticate()
	case "target", "make-test-space":
		a.target(x)
	case "spaces":
		a.spaces(x)
	case "read":
		a.read(x)
	case "new":
		a.newMessages(x)
	case "draft":
		d := a.CreateDraft(DraftInput{Target: x.pos(0), Text: a.draftText(x), Files: x.Flags["attach"], NoFooter: x.has("from-user") || x.has("no-footer"), Auto: x.has("auto")})
		for _, w := range strings.Split(a.Warn, ",") {
			if w = strings.TrimSpace(w); w != "" && strings.Contains(d.Text, w) {
				fmt.Fprintln(os.Stderr, "Draft contains a configured warning word")
				break
			}
		}
		fmt.Println(d.ID)
		fmt.Fprintln(os.Stderr, "SHA-256:", d.Hash)
	case "show", "send":
		if x.Cmd == "show" {
			jsonOut(a.Preview(x.pos(0)))
		} else {
			a.write(x, os.Stdout)
		}
	case "edit", "delete":
		a.write(x, os.Stdout)
	case "reveal", "allow", "pause":
		a.settings(x)
	case "attach-save", "attach-open", "emoji-open":
		a.media(x)
	case "emoji-dict":
		a.dictionary(x)
	case "watch":
		a.watch(x.pos(0))
	default:
		usage(x.Cmd)
	}
}

func Run(args []string) int {
	e := attempt(func() {
		home, e := os.UserHomeDir()
		store.Must(e)
		exe, e := os.Executable()
		store.Must(e)
		exe, e = filepath.EvalSymlinks(exe)
		store.Must(e)
		New(home, exe).Execute(args)
	})
	if e == invalid {
		return 2
	}
	if e != nil {
		fmt.Fprintln(os.Stderr, "gchat:", describe(e))
		return 1
	}
	return 0
}

var spaceID = regexp.MustCompile(`^spaces/[A-Za-z0-9_-]+$`)
var messageID = regexp.MustCompile(`^spaces/[A-Za-z0-9_-]+/messages/[A-Za-z0-9_.-]+$`)

func (a *App) authenticate() {
	a.Client.Auth(a.Login, a.Domain, func(u string) {
		if a.NoBrowser || !a.Run.Browser(u) {
			fmt.Fprintln(os.Stderr, "Open in your browser:", u)
		}
	})
}

package filter

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"math"
	"os"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/dlclark/regexp2"
	"github.com/justn-hyeok/gchat/internal/store"
)

const Prefix = "(필터링에 걸렸어요"

type Hit struct{ Rule, Value string }
type rule struct {
	name    string
	pattern *regexp2.Regexp
	group   int
}

func rx(p string) *regexp2.Regexp {
	r := regexp2.MustCompile(p, 0)
	r.MatchTimeout = 500 * time.Millisecond
	return r
}

func matches(r *regexp2.Regexp, s string) bool { ok, e := r.MatchString(s); store.Must(e); return ok }

func replace(r *regexp2.Regexp, s string, f regexp2.MatchEvaluator) string {
	v, e := r.ReplaceFunc(s, f, -1, -1)
	store.Must(e)
	return v
}

type Allow string

func (a Allow) List() []store.Object {
	var items []store.Object
	b, e := os.ReadFile(string(a))
	if e == nil && json.Unmarshal(b, &items) == nil {
		return items
	}
	return nil
}

func (a Allow) Save(items []store.Object) {
	if items == nil {
		items = []store.Object{}
	}
	store.Save(string(a), items)
}

func fingerprint(key []byte, value string) string {
	h := hmac.New(sha256.New, key)
	h.Write([]byte(value))
	return hex.EncodeToString(h.Sum(nil))
}

func (a Allow) Add(hit Hit) string {
	p := string(a)
	defer store.Lock(p+".lock", false)()
	if !store.Exists(p + ".key") {
		key := make([]byte, 32)
		_, e := rand.Read(key)
		store.Must(e)
		store.Write(p+".key", key)
	}
	key := store.Read(p + ".key")
	if len(key) != 32 {
		panic("invalid key")
	}
	fp := fingerprint(key, hit.Value)
	items := a.List()
	for _, x := range items {
		if x["hmac"] == fp {
			return fp[:10]
		}
	}
	a.Save(append(items, store.Object{"id": fp[:10], "rule": hit.Rule, "hmac": fp, "at": time.Now().Format("2006-01-02 15:04")}))
	return fp[:10]
}

var hexOnly = rx("^[0-9a-fA-F]+$")
var uuid = rx("(?i)^[a-f0-9]{8}(-[a-f0-9]{4}){3}-[a-f0-9]{12}$")

func longSecret(s string) bool {
	if matches(hexOnly, s) {
		return len(s) > 40
	}
	if matches(uuid, s) {
		return false
	}
	return strings.IndexFunc(s, unicode.IsLower) >= 0 && strings.IndexFunc(s, unicode.IsUpper) >= 0 && strings.IndexFunc(s, unicode.IsDigit) >= 0
}

var iso = rx(`^\d{4}-\d{2}-\d{2}(T[\d:.]+)?(Z|[+-]\d{2}:?\d{2})?$`)
var email = rx(`[\w.+-]+@[\w-]+(?:\.[\w-]+)+`)
var fullEmail = rx("^" + email.String() + "$")
var phone = rx(`(?<!\d)0\d{1,2}-?\d{3,4}-?\d{4}(?!\d)`)
var resolution = rx(`^\d{2,5}[x×X]\d{2,5}(?!\d)`)
var version = rx(`^v?\d+(\.\d+)+[\w.-]*$`)
var filename = rx(`^[\w-]+\.[a-z0-9]{1,5}$`)

func gibberish(t string) bool {
	s := strings.Trim(t, "()[]{}<>\"'.,!?;:")
	n := utf8.RuneCountInString(s)
	if n < 8 || strings.Contains(s, Prefix) || matches(DATE_OR_NUM, s) || matches(iso, s) || strings.Contains(s, "/") || matches(fullEmail, s) || matches(resolution, s) || matches(version, s) || (n <= 40 && matches(hexOnly, s)) {
		return false
	}
	if matches(filename, s) {
		r := []rune(strings.Split(s, ".")[0])
		if strings.IndexFunc(string(r[max(0, len(r)-4):]), unicode.IsDigit) < 0 {
			return false
		}
	}
	sym := strings.ContainsAny(s, "!@#$%^&*+=?~")
	classes := 0
	for _, b := range []bool{strings.IndexFunc(s, unicode.IsLower) >= 0, strings.IndexFunc(s, unicode.IsUpper) >= 0, strings.IndexFunc(s, unicode.IsDigit) >= 0, sym} {
		if b {
			classes++
		}
	}
	if classes < 3 {
		return false
	}
	count := map[rune]int{}
	order := []rune{}
	for _, c := range s {
		if count[c] == 0 {
			order = append(order, c)
		}
		count[c]++
	}
	ent := 0.
	for _, c := range order {
		p := float64(count[c]) / float64(n)
		ent -= p * math.Log2(p)
	}
	return sym && ent >= 2.8 || !sym && n >= 12 && ent >= 3.2
}

// An empty Allow always enforces outbound rules. Never return partial results on timeout.
// Text that cannot be checked is masked whole, so one odd message cannot block a room.
func (a Allow) Redact(text string) (out string, hits []Hit) {
	const unchecked = "검사 시간 초과"
	defer func() {
		if recover() != nil {
			out, hits = Prefix+". 규칙: "+unchecked+")", []Hit{{unchecked, ""}}
		}
	}()
	if text == "" {
		return "", nil
	}
	allowed := map[string]bool{}
	var key []byte
	if a != "" {
		for _, x := range a.List() {
			if v, ok := x["hmac"].(string); ok {
				allowed[v] = true
			}
		}
		if len(allowed) > 0 {
			key, _ = os.ReadFile(string(a) + ".key")
		}
	}
	mask := func(name, val string) string {
		if len(key) == 32 && allowed[fingerprint(key, val)] {
			return val
		}
		hits = append(hits, Hit{name, val})
		return Prefix + ". 규칙: " + name + ")"
	}
	apply := func(s string, rules []rule) string {
		for _, r := range rules {
			s = replace(r.pattern, s, func(m regexp2.Match) string {
				g := m.GroupByNumber(r.group)
				v := g.String()
				all := []rune(m.String())
				i := g.Index - m.Index
				return string(all[:i]) + mask(r.name, v) + string(all[i+g.Length:])
			})
		}
		return s
	}
	segment := func(s string) string {
		s = apply(s, plain)
		s = replace(LONG, s, func(m regexp2.Match) string {
			if longSecret(m.String()) {
				return mask("긴 비밀 문자열", m.String())
			}
			return m.String()
		})
		return replace(TOKEN, s, func(m regexp2.Match) string {
			if gibberish(m.String()) {
				return mask("의미 없는 문자열", m.String())
			}
			return m.String()
		})
	}
	runes := []rune(apply(text, blocks))
	pos := 0
	var b strings.Builder
	m, e := URL.FindRunesMatch(runes)
	store.Must(e)
	for m != nil {
		b.WriteString(segment(string(runes[pos:m.Index])))
		s := apply(m.String(), links)
		for _, r := range plain {
			if strings.HasPrefix(r.name, "키 형식") || r.name == "JWT" {
				s = apply(s, []rule{r})
			}
		}
		b.WriteString(s)
		pos = m.Index + m.Length
		m, e = URL.FindNextMatch(m)
		store.Must(e)
	}
	b.WriteString(segment(string(runes[pos:])))
	return b.String(), hits
}

func PII(s string) (out string) {
	defer func() {
		if recover() != nil {
			out = "(가림)"
		}
	}()
	for _, r := range []*regexp2.Regexp{email, phone} {
		s = replace(r, s, func(regexp2.Match) string { return "(가림)" })
	}
	return s
}

var humanRequest = rx("(?i)\\b(?:talk|speak|connect|transfer|switch)\\b.{0,32}\\b(?:human|person|agent)\\b")

// CallsHuman counts text it cannot check as a request, which only pauses assisted replies.
func CallsHuman(s string) (yes bool) {
	defer func() {
		if recover() != nil {
			yes = true
		}
	}()
	return matches(CALL_HUMAN, strings.Join(strings.Fields(s), "")) || matches(humanRequest, s)
}

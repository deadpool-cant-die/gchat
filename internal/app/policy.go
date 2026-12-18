package app

import (
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/justn-hyeok/gchat/internal/filter"
	"github.com/justn-hyeok/gchat/internal/store"
)

func (a *App) footer(alias string) string {
	for _, l := range strings.Split(optional(a.path("vip.txt"), ""), "\n") {
		if strings.TrimSpace(strings.SplitN(l, "#", 2)[0]) == alias {
			return first(a.VIPFooter, a.Footer)
		}
	}
	return a.Footer
}

func rules(h []filter.Hit) string {
	names := []string{}
	for _, x := range h {
		if !slices.Contains(names, x.Rule) {
			names = append(names, x.Rule)
		}
	}
	return strings.Join(names, ", ")
}

func block(text string) {
	if _, hits := filter.Allow("").Redact(text); len(hits) > 0 {
		die("비밀값으로 보이는 것이 있어 막음 — 걸린 규칙: %s (값은 표시 안 함)", rules(hits))
	}
}

// TooLong reports text that a person cannot check in one question. Two full Chat messages fit.
func TooLong(s string) bool { return utf8.RuneCountInString(s) > 12000 }

func (a *App) confirm(action, target, body string, files []Object, old ...string) {
	msg := fmt.Sprintf("%s %q\nRequested by %q\nMessage: %q", action, target, a.Run.Caller(), body)
	for _, s := range old {
		msg += fmt.Sprintf("\nCurrent text: %q", s)
	}
	for _, f := range files {
		msg += fmt.Sprintf("\nFile: %q (%v bytes) SHA-256 %s", f["path"], f["size"], f["sha256"])
	}
	ask := a.Ask
	if ask == nil {
		ask = a.Run.Confirm
	}
	if TooLong(msg) {
		die("Too long to review. Operation blocked")
	}
	if !ask(action, msg) {
		die("No interactive confirmation. Operation blocked")
	}
}

func (a *App) settings(x Args) {
	action, id := x.pos(0), x.pos(1)
	switch x.Cmd {
	case "pause":
		if action == "list" {
			st, keys := store.Ordered(a.path("state.json"))
			for _, k := range keys {
				if strings.HasPrefix(k, "autopause:") && str(st, k) != "" {
					fmt.Printf("%s\t%s\n", k[10:], st[k])
				}
			}
			return
		}
		if id == "" {
			die("방 별칭이 필요")
		}
		sp := a.resolve(id)
		a.update(func(st Object, _ []string) { delete(st, "autopause:"+sp) })
		fmt.Println("자동 답장 멈춤 풂:", id)
	case "allow":
		if action != "list" {
			defer store.Lock(a.path("allow.lock"), false)()
		}
		items := a.Allow.List()
		switch action {
		case "list":
			for _, v := range items {
				fmt.Printf("%s\t%s\t%s\n", v["id"], v["rule"], v["at"])
			}
			fmt.Printf("(%d개)\n", len(items))
		case "remove":
			left := []Object{}
			for _, v := range items {
				if v["id"] != id {
					left = append(left, v)
				}
			}
			if len(left) == len(items) {
				die("없는 id: %s", first(id, "None"))
			}
			a.Allow.Save(left)
			fmt.Println("뺌:", id)
		case "clear":
			a.Allow.Save(nil)
			fmt.Println("허용 목록 비움")
		}
	case "reveal":
		if !messageID.MatchString(action) {
			die("메시지 ID 형식 오류")
		}
		m := a.get(action, nil)
		_, h := a.Allow.Redact(str(m, "text"))
		offset := x.num("hit", 0)
		if x.has("hit") {
			if offset < 0 || offset >= len(h) {
				die("없는 자리: --hit %d", offset)
			}
			h = h[offset : offset+1]
		}
		if len(h) == 0 {
			die("이 메시지엔 가린 값이 없음")
		}
		a.confirm("Reveal", action, "Print masked data to stdout?", nil)
		allow := x.has("remember")
		if allow {
			a.confirm("Remember", action, "Unmask future matches in CLI reads?", nil)
		}
		ids := []string{}
		vals := []Object{}
		for i, hit := range h {
			if allow {
				ids = append(ids, a.Allow.Add(hit))
			}
			vals = append(vals, Object{"i": offset + i, "rule": hit.Rule, "value": hit.Value})
		}
		jsonOut(Object{"values": vals, "allowed": ids, "once": len(ids) == 0})
	}
}

func (a *App) change(x Args, out io.Writer) {
	id, text := x.pos(0), x.val("text")
	if x.Cmd == "edit" {
		block(text)
		if strings.Contains(text, filter.Prefix) {
			die("수정할 글에 '(필터링에 걸렸어요.)'가 있음 — 가린 원값이 지워지므로 막음")
		}
	}
	if !messageID.MatchString(id) {
		die("메시지 ID는 spaces/<방>/messages/<ID> 형식")
	}
	sp, _, _ := strings.Cut(id, "/messages/")
	t, keys := a.registry()
	alias := ""

	for _, k := range keys {
		if t[k] == sp {
			alias = k
			break
		}
	}
	if alias == "" {
		die("등록된 방의 메시지가 아님")
	}
	m := a.get(id, nil)
	if !mine(m, a.me()) || str(m, "name") != id {
		die("우리가 보낸 메시지만 수정·삭제할 수 있음")
	}
	old := a.masked(str(m, "text"))
	backup := func(suffix string) string {
		dir := a.path("backup")
		store.Must(os.MkdirAll(dir, 0700))
		store.Save(dir+"/"+strings.ReplaceAll(id, "/", "_")+suffix+".json", Object{"message": m})
		return dir
	}
	if x.Cmd == "edit" {
		fmt.Fprintf(out, "--- 지금\n%s\n--- 바꿀 내용\n%s\n---\n", old, text)
		if !x.has("go") {
			fmt.Fprintln(out, "dry-run: 바꾸지 않았음. 실제 수정은 --go")
			return
		}
		a.confirm("Edit", a.label(alias, sp)+" "+id, text, nil, old)
		defer store.Lock(a.path("targets.json.lock"), false)()
		if a.room(alias) != sp {
			die("대상 변경")
		}
		dir := backup("-" + time.Now().Format("20060102-150405.000"))
		a.Client.API("PATCH", id, Object{"text": text}, Query{"updateMask": "text"})
		fmt.Fprintf(out, "수정함: %s (백업 %s)\n", id, dir)
	} else {
		fmt.Fprintf(out, "--- 지울 메시지\n%s\n---\n", old)
		if !x.has("go") {
			fmt.Fprintln(out, "dry-run: 지우지 않았음. 실제 삭제는 --go")
			return
		}
		a.confirm("Delete", a.label(alias, sp)+" "+id, old, nil)
		defer store.Lock(a.path("targets.json.lock"), false)()
		if a.room(alias) != sp {
			die("대상 변경")
		}
		dir := backup("")
		a.Client.API("DELETE", id, nil, nil)
		fmt.Fprintf(out, "삭제함: %s (백업 %s)\n", id, dir)
	}
}

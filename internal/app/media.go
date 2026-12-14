package app

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/deadpool-cant-die/gchat/internal/store"
)

func attachments(m Object) []Object {
	out := []Object{}
	for i, x := range rows(m, "attachment") {
		ct := str(x, "contentType")
		kind := "file"
		if strings.HasPrefix(ct, "image/") {
			kind = "image"
		}
		out = append(out, Object{"i": i, "name": first(str(x, "contentName"), "?"), "kind": kind, "contentType": ct, "size": nil, "drive": has(x, "driveDataRef")})
	}
	return out
}

func (a *App) reply(m Object) Object {
	q := obj(m, "quotedMessageMetadata")
	if len(q) == 0 {
		return nil
	}
	t := a.masked(str(obj(q, "quotedMessageSnapshot"), "text"))
	return Object{"quote": line(first(strings.TrimSpace(t), "[첨부]"), 30)}
}

func emoji(e Object, names Query) string {
	c := obj(e, "customEmoji")
	return first(str(e, "unicode"), str(c, "emojiName"), names[str(c, "uid")], "?")
}

type reaction struct {
	emoji, uid string
	mine       bool
}

func (a *App) reactions(m Object, me string) []reaction {
	sums := rows(m, "emojiReactionSummaries")
	if len(sums) == 0 {
		return nil
	}
	names := Query{}
	for _, s := range sums {
		c := obj(obj(s, "emoji"), "customEmoji")
		if c != nil {
			names[str(c, "uid")] = str(c, "emojiName")
		}
	}
	out := []reaction{}
	for _, r := range a.pages(str(m, "name")+"/reactions", "reactions", Query{"pageSize": "200"}, 0) {
		uid := str(obj(r, "user"), "name")
		out = append(out, reaction{emoji(obj(r, "emoji"), names), uid, uid == me})
	}
	return out
}

const header = "이모지 | 횟수 | 뜻 | 주로 쓴 사람 | 방 | 예시 맥락 | 그림"

type dictionary map[string][]string

func (a *App) meanings() (dictionary, []string) {
	d := dictionary{}
	keys := []string{}
	for _, l := range strings.Split(optional(a.path("emoji-dict.md"), ""), "\n") {
		l = strings.TrimSpace(l)
		if !strings.HasPrefix(l, "|") {
			continue
		}
		cells := strings.Split(strings.Trim(l, "|"), "|")
		for i, c := range cells {
			cells[i] = strings.TrimSpace(c)
		}
		if len(cells) == 7 && cells[0] != "이모지" && strings.Trim(cells[0], "-: ") != "" {
			if d[cells[0]] == nil {
				keys = append(keys, cells[0])
			}
			d[cells[0]] = cells
		}
	}
	return d, keys
}

var confidence = regexp.MustCompile(`\s*\((확정|추정)\)`)

func (d dictionary) meaning(e string) string {
	if d[e] == nil {
		return e
	}
	raw := d[e][2]
	s := cut(strings.TrimSpace(confidence.ReplaceAllString(raw, "")), 12)
	if s == "" {
		return e
	}
	if strings.Contains(raw, "(추정)") {
		s += "?"
	}
	return e + "(" + s + ")"
}

func (a *App) format(rs []reaction) string {
	if len(rs) == 0 {
		return ""
	}
	d, _ := a.meanings()
	keys := []string{}
	counts := map[string]int{}
	self := map[string]bool{}
	for _, r := range rs {
		if _, ok := counts[r.emoji]; !ok {
			keys = append(keys, r.emoji)
			counts[r.emoji] = 0
		}
		if r.mine {
			self[r.emoji] = true
		} else {
			counts[r.emoji]++
		}
	}
	out := []string{}
	for _, e := range keys {
		who := []string{}
		if self[e] {
			who = append(who, "나")
		}
		if n := counts[e]; n == 1 {
			who = append(who, "상대")
		} else if n > 1 {
			who = append(who, fmt.Sprintf("상대 %d", n))
		}
		out = append(out, d.meaning(e)+" "+strings.Join(who, "·"))
	}
	return strings.Join(out, ", ")
}

func (a *App) reactionText(m Object, me string) string {
	var rs []reaction
	if attempt(func() { rs = a.reactions(m, me) }) == nil {
		return a.format(rs)
	}
	d, _ := a.meanings()
	out := []string{}
	for _, s := range rows(m, "emojiReactionSummaries") {
		n := any("?")
		if has(s, "reactionCount") {
			n = s["reactionCount"]
		}
		out = append(out, fmt.Sprintf("%s %v개", d.meaning(emoji(obj(s, "emoji"), nil)), n))
	}
	return strings.Join(out, ", ")
}

const noScope = "chat.customemojis.readonly 권한이 없어 그림을 못 받음. gchat auth 다시 필요"

func (a *App) image(key string) (string, []byte) {
	if !strings.HasPrefix(key, "customEmojis/") {
		key = "customEmojis/" + key
	}
	var e Object
	failure := attempt(func() { e = a.get(key, nil) })
	if failure != nil {
		if status(failure) == 401 || status(failure) == 403 {
			die(noScope)
		}
		panic(failure)
	}
	uri := str(e, "temporaryImageUri")
	if uri == "" {
		die("그림 주소(temporaryImageUri)가 없음")
	}
	data, ct := a.Client.Image(uri)
	if !strings.HasPrefix(ct, "image/") {
		die("그림이 아님(%s)", first(ct, "종류 모름"))
	}
	ext := strings.Split(ct[6:], ";")[0]
	if ext == "" || strings.ContainsAny(ext, "/\\") {
		die("그림 형식 오류")
	}
	return strings.ReplaceAll(strings.Trim(first(str(e, "emojiName"), "emoji"), ":"), "/", "_") + "." + ext, data
}

func (a *App) media(x Args) {
	var name string
	var b []byte
	if x.Cmd == "emoji-open" {
		name, b = a.image(x.pos(0))
	} else {
		id := x.pos(0)
		if !messageID.MatchString(id) {
			die("메시지 ID 형식 오류")
		}
		m := a.get(id, nil)
		xs := rows(m, "attachment")
		i := x.num("i", 0)
		if i < 0 || i >= len(xs) {
			die("없는 첨부: --i %d", i)
		}
		f := xs[i]
		if has(f, "driveDataRef") {
			jsonOut(Object{"drive": "https://drive.google.com/open?id=" + str(obj(f, "driveDataRef"), "driveFileId"), "note": "드라이브 파일이라 브라우저로 열기"})
			return
		}
		name = filepath.Base(first(str(f, "contentName"), "file"))
		if strings.HasPrefix(name, ".") || name == "." || name == ".." || name == "/" {
			name = "file"
		}
		ct := str(f, "contentType")
		if x.Cmd == "attach-open" && !strings.HasPrefix(ct, "image/") {
			die("사진만 열 수 있음(%s) — 파일은 gchat attach-save", first(ct, "종류 모름"))
		}
		resource := str(obj(f, "attachmentDataRef"), "resourceName")
		if resource == "" {
			die("첨부 주소 없음")
		}
		b = a.Client.Media(resource)
	}
	if x.Cmd == "attach-save" {
		d := a.expand(first(x.val("dir"), a.Download))
		store.Must(os.MkdirAll(d, 0700))
		ext := filepath.Ext(name)
		if ext == name {
			ext = ""
		}
		for i := 1; ; i++ {
			p := filepath.Join(d, name)
			if i > 1 {
				p = filepath.Join(d, fmt.Sprintf("%s (%d)%s", strings.TrimSuffix(name, ext), i, ext))
			}
			f, e := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
			if os.IsExist(e) {
				continue
			}
			store.Must(e)
			defer f.Close()
			_, e = f.Write(b)
			store.Must(e)
			store.Must(f.Close())
			fmt.Println(p)
			return
		}
	}
	switch http.DetectContentType(b) {
	case "image/jpeg":
		name = "preview.jpg"
	case "image/png":
		name = "preview.png"
	case "image/gif":
		name = "preview.gif"
	default:
		die("Unsupported image")
	}
	if !a.Run.Preview(name, b) {
		die("미리보기 실패")
	}
	jsonOut(Object{"opened": name, "deleteAfterSec": 600})
}

type counts struct {
	keys []string
	n    map[string]int
}

func (c *counts) add(s string, n int) {
	if c.n == nil {
		c.n = map[string]int{}
	}
	if _, ok := c.n[s]; !ok {
		c.keys = append(c.keys, s)
	}
	c.n[s] += n
}

func (c *counts) sorted() []string {
	sort.SliceStable(c.keys, func(i, j int) bool { return c.n[c.keys[i]] > c.n[c.keys[j]] })
	return c.keys
}

func (c *counts) top() string {
	out := []string{}
	for _, s := range c.sorted() {
		out = append(out, fmt.Sprintf("%s %d", s, c.n[s]))
		if len(out) == 3 {
			break
		}
	}
	return strings.Join(out, ", ")
}

type stat struct {
	rooms, who counts
	examples   []string
	uid        string
}

func (a *App) dictionary(x Args) {
	defer store.Lock(a.path("emoji-dict.lock"), false)()
	days, limit, budget, images := x.num("days", 30), x.num("max", 500), x.num("who", 300), x.num("images", 0)
	me, after := a.me(), since(strconv.Itoa(days)+"d")
	stats := map[string]*stat{}
	totals := counts{}
	for _, room := range a.Spaces() {
		sp := str(room, "space")
		ms := []Object{}
		who := Query{}
		failure := attempt(func() {
			for _, m := range a.pages(sp+"/messages", "messages", Query{"pageSize": strconv.Itoa(limit), "orderBy": "createTime desc", "filter": fmt.Sprintf(`createTime > "%s"`, after)}, limit) {
				if len(list(m, "emojiReactionSummaries")) > 0 {
					ms = append(ms, m)
				}
			}
			if len(ms) > 0 && budget > 0 {
				for _, p := range a.members(sp) {
					who[str(p, "name")] = str(p, "displayName")
				}
			}
		})
		if failure != nil {
			fmt.Fprintf(os.Stderr, "건너뜀 %s: %s\n", room["name"], describe(failure))
			continue
		}
		for _, m := range ms {
			ctx := strings.ReplaceAll(cut(a.preview(m), 40), "|", "/")
			for _, s := range rows(m, "emojiReactionSummaries") {
				e := emoji(obj(s, "emoji"), nil)
				if stats[e] == nil {
					stats[e] = &stat{uid: str(obj(obj(s, "emoji"), "customEmoji"), "uid")}
				}
				st := stats[e]
				n := 1
				if has(s, "reactionCount") {
					n = int(number(s, "reactionCount"))
				}
				totals.add(e, n)
				st.rooms.add(str(room, "name"), 1)
				if ctx != "" && len(st.examples) < 2 && (len(st.examples) == 0 || st.examples[0] != ctx) {
					st.examples = append(st.examples, ctx)
				}
			}
			if budget > 0 {
				budget--
				attempt(func() {
					for _, r := range a.reactions(m, me) {
						name := first(who[r.uid], "?")
						if r.mine {
							name = "나"
						}
						if st := stats[r.emoji]; st != nil {
							st.who.add(name, 1)
						}
					}
				})
			}
		}
	}
	old, keys := a.meanings()
	imgOK := true
	table := [][]string{}
	for _, e := range totals.sorted() {
		st := stats[e]
		prev := old[e]
		if prev == nil {
			prev = make([]string, 7)
		}
		if imgOK && st.uid != "" && prev[6] == "" && images > 0 {
			images--
			var name string
			var b []byte
			failure := attempt(func() { name, b = a.image("customEmojis/" + st.uid) })
			if failure == nil {
				dir := a.path("emoji-img")
				store.Must(os.MkdirAll(dir, 0700))
				store.Must(os.Chmod(dir, 0700))
				p := filepath.Join(dir, name)
				store.Write(p, b)
				prev[6] = "~" + strings.TrimPrefix(p, a.Home)
			} else if describe(failure) == noScope || status(failure) == 401 || status(failure) == 403 {
				imgOK = false
			}
		}
		table = append(table, []string{e, strconv.Itoa(totals.n[e]), prev[2], st.who.top(), st.rooms.top(), strings.Join(st.examples, " / "), prev[6]})
	}
	for _, e := range keys {
		if stats[e] == nil && strings.HasSuffix(old[e][2], "(확정)") {
			table = append(table, old[e])
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "# gchat 반응 사전\n\n%s 기준, 방마다 최근 %d일·최대 %d개. 뜻 칸은 고쳐도 다시 만들 때 남는다. 끝에 (확정)을 붙이면 안 보이게 돼도 줄이 남는다.\n\n| %s |\n|%s\n", time.Now().Format("2006-01-02 15:04"), days, limit, header, strings.Repeat("---|", 7))
	for _, row := range table {
		for i, c := range row {
			row[i] = strings.ReplaceAll(c, "|", "/")
		}
		fmt.Fprintf(&b, "| %s |\n", strings.Join(row, " | "))
	}
	path := a.path("emoji-dict.md")
	store.Write(path, []byte(b.String()))
	fmt.Printf("%s %d줄\n", path, len(table))
	if !imgOK {
		fmt.Println("그림:", noScope)
	}
}

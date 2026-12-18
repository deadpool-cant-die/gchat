package app

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"fmt"
	"io"
	"mime"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/justn-hyeok/gchat/internal/filter"
	"github.com/justn-hyeok/gchat/internal/store"
)

var draftID = regexp.MustCompile(`^\d{8}-\d{6}(-\d+)?$`)

const draftTime = "20060102-150405"
const maxAttach = 200 << 20

type Preview struct {
	ID          string `json:"id"`
	Target      string `json:"target"`
	Space       string `json:"space"`
	Text        string `json:"text"`
	Hash        string `json:"hash"`
	Status      string `json:"status"`
	Attachments int    `json:"attachments"`
	Room        string `json:"room,omitempty"`
}

func draftHash(d Object) string {
	return fmt.Sprintf("%x", sha256.Sum256(store.Encode(Object{"auto": d["auto"], "space": d["space"], "target": d["target"], "text": d["text"], "attach": d["attach"]})))
}

func (a *App) view(d Object) Preview {
	if d["hash"] != draftHash(d) {
		die("Invalid draft hash")
	}
	return Preview{str(d, "id"), a.masked(str(d, "target")), str(d, "space"), a.masked(str(d, "text")), str(d, "hash"), str(d, "status"), len(list(d, "attach")), ""}
}

func (a *App) draftPath(id string) string {
	if !draftID.MatchString(id) {
		die("Invalid draft id")
	}
	privateDir(a.Drafts)
	p := filepath.Join(a.Drafts, id+".json")
	fi, e := os.Lstat(p)
	if e != nil || !fi.Mode().IsRegular() || fi.Size() > 2<<20 {
		die("Invalid draft")
	}
	return p
}

func (a *App) Preview(id string) Preview {
	d := store.Load(a.draftPath(id))
	if d["id"] != id || d["space"] != a.room(str(d, "target")) {
		die("Draft destination changed")
	}
	return a.view(d)
}

func (a *App) DraftList() []Preview {
	out := []Preview{}
	privateDir(a.Drafts)
	files, e := os.ReadDir(a.Drafts)
	store.Must(e)
	for _, f := range files {
		id, ok := strings.CutSuffix(f.Name(), ".json")
		if ok && draftID.MatchString(id) {
			d := store.Load(a.draftPath(id))
			if d["status"] == "draft" {
				out = append(out, a.view(d))
			}
		}
	}
	return out
}

func (a *App) inspect(path string) (Object, []byte) {
	p, e := filepath.EvalSymlinks(a.expand(path))
	if e != nil {
		die("첨부 파일 없음: %s", path)
	}
	p, e = filepath.Abs(p)
	store.Must(e)
	info, e := os.Stat(p)
	if e != nil || !info.Mode().IsRegular() {
		die("첨부 파일 없음: %s", path)
	}
	name := filepath.Base(p)
	block(name)
	low := strings.ToLower(p)
	home, e := filepath.EvalSymlinks(a.Home)
	store.Must(e)
	if info.Size() > maxAttach {
		die("첨부가 200MB를 넘음: %s", name)
	}
	banned := strings.HasPrefix(name, ".") || strings.Contains(low, "secret") || strings.HasSuffix(low, ".json") && strings.Contains(strings.ToLower(name), "token")
	for _, dir := range []string{".config", ".ssh", ".aws"} {
		if strings.HasPrefix(low, strings.ToLower(filepath.Join(home, dir))+"/") {
			banned = true
		}
	}
	for _, dir := range []string{a.Dir, a.Drafts} {
		if real, e := filepath.EvalSymlinks(dir); e == nil && strings.HasPrefix(low, strings.ToLower(real)+"/") {
			banned = true
		}
	}
	for _, sensitive := range []string{a.Client.Secret, a.Client.Token} {
		if fi, e := os.Stat(sensitive); e == nil && os.SameFile(info, fi) {
			banned = true
		}
	}
	if banned || strings.Contains(strings.TrimPrefix(low, strings.ToLower(home)), "/.") || strings.HasSuffix(low, ".pem") || strings.HasSuffix(low, ".key") || strings.HasSuffix(low, ".env") {
		die("비밀 파일일 수 있는 경로라 첨부 거부: %s", name)
	}
	f, e := os.Open(p)
	store.Must(e)
	defer f.Close()
	fi, e := f.Stat()
	store.Must(e)
	if !os.SameFile(info, fi) {
		die("첨부 변경")
	}
	b, e := io.ReadAll(io.LimitReader(f, maxAttach+1))
	store.Must(e)
	if len(b) > maxAttach {
		die("첨부가 200MB를 넘음: %s", name)
	}
	if utf8.Valid(b) {
		if len(b) > 1<<20 {
			die("Text attachment too large to scan")
		}
		if _, h := filter.Allow("").Redact(string(b)); len(h) > 0 {
			die("첨부 %s에 비밀값으로 보이는 것이 있어 막음 — 걸린 규칙: %s", name, rules(h))
		}
	}
	return Object{"path": p, "name": name, "size": len(b), "sha256": fmt.Sprintf("%x", sha256.Sum256(b))}, b
}

func (a *App) draftText(x Args) string {
	if x.has("file") {
		_, data := a.inspect(x.val("file"))
		return strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(string(data))
	}
	return x.val("text")
}

type DraftInput struct {
	Target, Text   string
	Files          []string
	NoFooter, Auto bool
}

func (a *App) CreateDraft(in DraftInput) Preview {
	alias, text, paths, noFooter := in.Target, in.Text, in.Files, in.NoFooter
	sp := a.room(alias)
	if in.Auto {
		a.checkAuto(alias, sp)
	}
	if len(text) > 32000 || len(paths) > 10 || len(alias) > 128 {
		die("Draft too large")
	}
	if !utf8.ValidString(text) || strings.ContainsRune(text, 0) {
		die("본문 인코딩 오류")
	}
	files := []any{}
	for _, path := range paths {
		f, _ := a.inspect(path)
		files = append(files, f)
	}
	if strings.TrimSpace(text) == "" && len(files) == 0 {
		die("본문이 비었음")
	}
	text = strings.TrimSpace(text)
	if footer := a.footer(alias); !noFooter && footer != "" && text != "" {
		text += "\n\n" + footer
	}
	if len(text) > 32000 || strings.ContainsRune(text, 0) {
		die("Draft too large")
	}
	block(text)
	d := Object{"auto": in.Auto, "space": sp, "target": alias, "text": text, "status": "draft", "attach": files}
	d["hash"] = draftHash(d)
	privateDir(a.Drafts)
	defer store.Lock(filepath.Join(a.Drafts, "create.lock"), false)()
	base := time.Now().Format(draftTime)
	for i := 1; ; i++ {
		id := base
		if i > 1 {
			id += "-" + strconv.Itoa(i)
		}
		p := filepath.Join(a.Drafts, id+".json")
		if store.Exists(p) {
			continue
		}
		d["id"] = id
		store.Save(p, d)
		return a.view(d)
	}
}

func (a *App) verified(f Object) []byte {
	path := str(f, "path")
	if store.Exists(path) {
		real, b := a.inspect(path)
		if real["sha256"] == f["sha256"] && real["path"] == path && real["name"] == f["name"] && float64(len(b)) == number(f, "size") {
			return b
		}
	}
	die("첨부 %s이(가) 초안 뒤 바뀌었거나 사라짐", f["name"])
	return nil
}

func (a *App) upload(sp string, f Object) Object {
	b := a.verified(f)
	name := str(f, "name")
	ct := first(mime.TypeByExtension(filepath.Ext(name)), "application/octet-stream")
	nonce := make([]byte, 8)
	_, e := rand.Read(nonce)
	store.Must(e)
	boundary := fmt.Sprintf("gchat%x", nonce)
	head := fmt.Sprintf("--%s\r\nContent-Type: application/json; charset=UTF-8\r\n\r\n%s\r\n--%s\r\nContent-Type: %s\r\n\r\n", boundary, store.Encode(Object{"filename": name}), boundary, ct)
	return a.Client.Upload(sp, "multipart/related; boundary="+boundary, io.MultiReader(strings.NewReader(head), bytes.NewReader(b), strings.NewReader("\r\n--"+boundary+"--\r\n")))
}

func comma(n int) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

type Delivery struct {
	Status  string `json:"status" jsonschema:"sent, not_sent, or unknown"`
	Message string `json:"message,omitempty"`
	Note    string `json:"note,omitempty"`
}

// Send delivers a reviewed draft after the desktop dialog and reports an outcome instead of failing,
// so a caller never mistakes an uncertain delivery for one that is safe to retry.
func (a *App) Send(id, hash string) Delivery {
	failure := attempt(func() { a.deliver(id, hash, true, io.Discard) })
	d := store.Load(a.draftPath(id))
	switch d["status"] {
	case "sent":
		return Delivery{Status: "sent", Message: str(d, "message")}
	case "sending":
		return Delivery{Status: "unknown", Note: "The message may have been delivered. Read the room and ask the user. Do not send or draft it again."}
	}
	return Delivery{Status: "not_sent", Note: describe(failure)}
}

func (a *App) deliver(id, hash string, confirmed bool, out io.Writer) {
	p := a.draftPath(id)
	unlock := store.Lock(p+".lock", true)
	if unlock == nil {
		die("Draft in use")
	}
	defer unlock()
	d := store.Load(p)
	alias, text := str(d, "target"), str(d, "text")
	switch d["status"] {
	case "sent":
		die("이미 보냄: %s", d["message"])
	case "sending":
		die("전에 보내다 멈춘 초안 — 실제로 나갔는지 gchat read %s 로 직접 확인(다시 보내지 않음)", alias)
	case "draft":
	default:
		die("보낼 수 없는 초안(%s): %s", d["status"], str(d, "note"))
	}
	if d["id"] != id {
		die("초안 ID 불일치")
	}
	created, e := time.ParseInLocation(draftTime, id[:15], time.Local)
	store.Must(e)
	if time.Since(created) > 48*time.Hour {
		die("48시간 넘은 초안 — 다시 draft 해서 사용자에게 보여 준 뒤 승인받기")
	}
	h := draftHash(d)
	if d["hash"] != h || hash != h {
		die("초안 내용이 승인 해시와 다름(draft/show 뒤 바뀜) — 다시 draft·show 하고 승인받기")
	}
	block(text)
	sp := a.room(alias)
	if d["space"] != sp {
		die("초안 뒤 대상 방 변경 — 다시 승인 필요")
	}
	files := rows(d, "attach")
	for _, f := range files {
		a.verified(f)
	}
	fmt.Fprintf(out, "Target %q (%s)\n%s\n", alias, sp, text)
	for _, f := range files {
		fmt.Fprintf(out, "첨부: %s (%s바이트) — 사진·파일 속 비밀정보는 직접 확인\n", f["name"], comma(int(number(f, "size"))))
	}
	if !confirmed {
		fmt.Fprintln(out, "dry-run: 보내지 않았음. 실제 전송은 --go")
		return
	}
	if d["auto"] == true {
		defer store.Lock(a.path("auto.lock"), false)()
		a.checkAuto(alias, sp)
	}
	a.confirm("Send", a.label(alias, sp), text, files)
	check := func() {
		if c := a.Client.Context; c != nil && c.Err() != nil {
			die("Request cancelled before sending")
		}
		if d["auto"] == true && a.state()["autopause:"+sp] != nil {
			die("Assisted replies paused")
		}
		current := store.Load(p)
		if current["status"] != "draft" || current["id"] != id || draftHash(current) != h || current["hash"] != h || a.room(alias) != sp {
			die("전송 직전 초안 또는 대상 변경")
		}
		if time.Since(created) > 48*time.Hour {
			die("48시간 넘은 초안")
		}
	}
	check()
	if d["auto"] == true {
		a.checkAuto(alias, sp)
		a.reserveAuto(sp)
	}
	body := Object{}
	if text != "" {
		body["text"] = text
	}
	if len(files) > 0 {
		uploads := []Object{}
		for _, f := range files {
			uploads = append(uploads, a.upload(sp, f))
		}
		body["attachment"] = uploads
		check()
	}
	// Serialize the final alias check with target changes, including across uploads.
	defer store.Lock(a.path("targets.json.lock"), false)()
	check()

	d["status"] = "sending"
	store.Save(p, d)
	var result Object
	failure := attempt(func() { result = a.Client.API("POST", sp+"/messages", body, Query{"messageId": "client-" + id}) })
	if failure != nil {
		code := status(failure)
		if code >= 400 && code < 500 && code != 408 && code != 409 && code != 429 {
			d["status"] = "draft"
			store.Save(p, d)
		}
		panic(failure)
	}
	if str(result, "name") == "" {
		die("전송 응답 불명확")
	}
	d["status"] = "sent"
	d["message"] = result["name"]

	d["sent_at"] = time.Now().Format("2006-01-02T15:04:05.000000")
	store.Save(p, d)
	fmt.Fprintln(out, "보냄:", result["name"])
}

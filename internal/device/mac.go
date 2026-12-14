package device

import (
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/deadpool-cant-die/gchat/internal/store"
)

type Result struct {
	Out, Err string
	Code     int
}
type Runner func(time.Duration, string, string, ...string) Result

func Run(timeout time.Duration, input, name string, args ...string) Result {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	c := exec.CommandContext(ctx, name, args...)
	c.Stdin = strings.NewReader(input)
	var out, err bytes.Buffer
	c.Stdout = &out
	c.Stderr = &err
	e := c.Run()
	code := 0
	if e != nil {
		code = -1
		if c.ProcessState != nil {
			code = c.ProcessState.ExitCode()
		}
	}
	return Result{strings.TrimSpace(out.String()), strings.TrimSpace(err.String()), code}
}

func quote(s string) string {
	return "\"" + strings.NewReplacer("\\", "\\\\", "\"", "\\\"").Replace(s) + "\""
}

func (r Runner) Caller() string {
	v := r(5*time.Second, "", "/bin/ps", "-o", "comm=", "-p", strconv.Itoa(os.Getppid())).Out
	if v == "" {
		return "?"
	}
	return filepath.Base(v)
}

func (r Runner) Browser(link string) bool {
	if runtime.GOOS == "darwin" {
		return r(10*time.Second, "", "/usr/bin/open", link).Code == 0
	} else if runtime.GOOS == "linux" {
		return r(10*time.Second, "", "/usr/bin/xdg-open", link).Code == 0
	}
	return false
}

func (r Runner) Confirm(action, msg string) bool {
	switch runtime.GOOS {
	case "linux":
		result := r(300*time.Second, msg, "/usr/bin/zenity", "--text-info", "--title=gchat "+action, "--checkbox=I reviewed this action", "--ok-label="+action, "--cancel-label=Cancel")
		return result.Code == 0
	case "darwin":
		script := fmt.Sprintf(`with timeout of 320 seconds
 set answer to display dialog %s with title "gchat" buttons {"Cancel", "%s"} default button "Cancel" cancel button "Cancel" giving up after 300
 if gave up of answer then return "Cancel"
 return button returned of answer
end timeout`, quote(msg), action)
		result := r(325*time.Second, script, "/usr/bin/osascript", "-")
		return result.Code == 0 && result.Out == action
	}
	return false
}

func (r Runner) Notify(kind string) bool {
	if runtime.GOOS == "darwin" {
		return r(10*time.Second, "display notification "+quote(kind)+` with title "gchat"`, "/usr/bin/osascript", "-").Code == 0
	}
	return r(10*time.Second, "", "/usr/bin/notify-send", "gchat", kind).Code == 0
}

func (r Runner) Preview(name string, data []byte) bool {
	d, e := os.MkdirTemp("", "gchat-open-")
	store.Must(e)
	p := filepath.Join(d, filepath.Base(name))
	store.Write(p, data)
	// Fixed script, directory is a separate positional argument.
	c := exec.Command("/bin/sh", "-c", `/bin/sleep 600 && /bin/rm -rf -- "$1"`, "gchat", d)
	c.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if e = c.Start(); e != nil {
		os.RemoveAll(d)
		return false
	}
	c.Process.Release()
	if runtime.GOOS == "linux" {
		return r(30*time.Second, "", "/usr/bin/xdg-open", p).Code == 0
	}
	return r(30*time.Second, "", "/usr/bin/open", "-a", "Preview", p).Code == 0
}

func escape(s string) string {
	var b bytes.Buffer
	store.Must(xml.EscapeText(&b, []byte(s)))
	return b.String()
}

func Plist(label, exe, dir string) []byte {
	return []byte(fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>Label</key><string>%s</string>
<key>ProgramArguments</key><array><string>%s</string><string>watch</string><string>tick</string></array>
<key>StartInterval</key><integer>60</integer>
<key>RunAtLoad</key><true/>
<key>EnvironmentVariables</key><dict><key>GCHAT_CONFIG_DIR</key><string>%s</string></dict>
</dict></plist>
`, escape(label), escape(exe), escape(dir)))
}

func (r Runner) Launch(action, path, label string) bool {
	domain := "gui/" + strconv.Itoa(os.Getuid())
	if action == "print" {
		domain += "/" + label
		return r(15*time.Second, "", "/bin/launchctl", action, domain).Code == 0
	}
	return r(15*time.Second, "", "/bin/launchctl", action, domain, path).Code == 0
}

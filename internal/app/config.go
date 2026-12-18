package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/justn-hyeok/gchat/internal/chat"
	"github.com/justn-hyeok/gchat/internal/device"
	"github.com/justn-hyeok/gchat/internal/filter"
	"github.com/justn-hyeok/gchat/internal/store"
)

func privateDir(dir string) {
	if !filepath.IsAbs(dir) {
		die("Use an absolute configuration path")
	}
	store.Must(os.MkdirAll(dir, 0700))
	fi, err := os.Lstat(dir)
	store.Must(err)
	if !fi.IsDir() || fi.Mode().Perm()&0077 != 0 || fi.Sys().(*syscall.Stat_t).Uid != uint32(os.Getuid()) {
		die("Expected an owner-only directory (0700)")
	}
}

func New(home, exe string) *App {
	a := &App{Home: home, Exe: exe, Run: device.Run}
	a.Dir = filepath.Clean(a.expand(first(os.Getenv("GCHAT_CONFIG_DIR"), "~/.config/gchat-public")))
	privateDir(a.Dir)
	env := Query{}
	for _, l := range strings.Split(optional(a.path(".env"), ""), "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(l), "=")
		if !ok || strings.HasPrefix(k, "#") {
			continue
		}
		v = strings.TrimSpace(v)
		if len(v) >= 2 && (v[0] == '"' || v[0] == '\'') && v[0] == v[len(v)-1] {
			v = v[1 : len(v)-1]
		}
		env[strings.TrimSpace(k)] = v
	}
	get := func(k string) string {
		k = "GCHAT_" + k
		if v, ok := os.LookupEnv(k); ok {
			return v
		}
		return env[k]
	}
	path := func(k, d string) string {
		v := a.expand(first(get(k), d))
		if filepath.IsAbs(v) {
			return filepath.Clean(v)
		}
		return a.path(v)
	}
	a.Client = &chat.Client{Secret: path("CLIENT_SECRET", "client_secret.json"), Token: path("TOKEN", "token.json"), Slots: make(chan struct{}, 4)}
	if a.Client.Secret == a.Client.Token {
		die("Separate OAuth client and session paths required")
	}
	if os.Getenv("GCHAT_REMOTE") != "1" { // Saved masking exceptions stay on this computer.
		a.Allow = filter.Allow(a.path("allow"))
	}
	a.Drafts = path("DRAFTS_DIR", "drafts")
	a.Download = path("DOWNLOAD_DIR", "~/Downloads")
	a.Footer = get("FOOTER")
	a.VIPFooter = get("FOOTER_VIP")
	a.Warn = get("WARN_WORDS")
	a.SelfRoom = "self"
	a.Login = get("LOGIN_HINT")
	a.Domain = get("WORKSPACE_DOMAIN")
	a.Email = get("MY_EMAIL")
	a.NoBrowser = get("NO_BROWSER") == "1"
	a.Watch = get("WATCH") == "1"
	a.Hook = get("WATCH_NOTIFY_CMD")
	a.Location = time.Local
	if tz := get("TZ"); tz != "" {
		loc, e := time.LoadLocation(tz)
		store.Must(e)
		a.Location = loc
	}
	return a
}

func create(p string, data []byte) {
	f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if os.IsExist(err) {
		return
	}
	store.Must(err)
	defer f.Close()
	_, err = f.Write(data)
	store.Must(err)
	store.Must(f.Sync())
}

func (a *App) setup(client string) {
	create(a.path(".env"), []byte("# GCHAT_WATCH=0\n# GCHAT_FOOTER=\n"))
	create(a.path("targets.json"), []byte("{}\n"))
	create(a.path("vip.txt"), nil)
	if client != "" {
		cred := obj(store.Load(a.expand(client)), "installed")
		if str(cred, "client_id") == "" || str(cred, "client_secret") == "" || cred["token_uri"] != "https://oauth2.googleapis.com/token" {
			die("Expected Google Desktop OAuth JSON")
		}
		if store.Exists(a.Client.Secret) {
			die("Client file exists, refusing to replace it")
		}
		create(a.Client.Secret, store.Encode(Object{"installed": cred}))
	}
	a.config()
}

func (a *App) config() {
	jsonOut(Object{"configDir": a.Dir, "clientConfigured": store.Exists(a.Client.Secret), "tokenStored": store.Exists(a.Client.Token), "footer": a.Footer != "", "watch": a.Watch, "hook": a.Hook != "", "timezone": a.Location.String(), "version": Version})
}

func Open() (a *App, err error) {
	if attempt(func() {
		h, e := os.UserHomeDir()
		store.Must(e)
		exe, e := os.Executable()
		store.Must(e)
		a = New(h, exe)
	}) != nil {
		return nil, fmt.Errorf("cannot load gchat configuration")
	}
	return a, nil
}

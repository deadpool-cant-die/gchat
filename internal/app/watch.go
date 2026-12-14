package app

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/deadpool-cant-die/gchat/internal/device"
	"github.com/deadpool-cant-die/gchat/internal/store"
)

func (a *App) watch(action string) {
	defer store.Lock(a.path("watch.lock"), false)()
	label := fmt.Sprintf("local.gchat.public.%x", sha256.Sum256([]byte(a.Dir)))
	pl := filepath.Join(a.Home, "Library/LaunchAgents", label+".plist")
	mac := runtime.GOOS == "darwin"
	switch action {
	case "off":
		a.patch(Object{"watch": false})
		if mac && store.Exists(pl) {
			if !a.Run.Launch("bootout", pl, label) && a.Run.Launch("print", pl, label) {
				die("Failed to unload agent")
			}
			store.Must(os.Remove(pl))
		}
		return
	case "status":
		st := a.state()
		jsonOut(Object{"enabled": a.Watch && st["watch"] == true, "scheduled": mac && a.Run.Launch("print", pl, label), "lastTick": st["lastTick"]})
		return
	}
	if !a.Watch {
		die("Set GCHAT_WATCH=1 in the profile first")
	}
	if action == "on" {
		if mac {
			if a.Run.Launch("print", pl, label) && !a.Run.Launch("bootout", pl, label) {
				die("Cannot reload agent")
			}
			store.Write(pl, device.Plist(label, a.Exe, a.Dir))
			if !a.Run.Launch("bootstrap", pl, label) {
				die("Cannot register agent")
			}
		} else {
			fmt.Println("Schedule gchat watch tick every 60 seconds for this profile.")
		}
		a.patch(Object{"watch": true, "watchStart": stamp()})
		return
	}
	a.tick(time.Now())
}

const reminderDelay = 180 * time.Second

type roomState struct {
	Cursor  Cursor
	Pending []Event
	Start   string
}

func (a *App) tick(at time.Time) {
	st := a.state()
	if st["watch"] != true {
		die("Run gchat watch on first")
	}
	me := a.me()
	if me == "" {
		die("Cannot identify account")
	}
	unique := map[string]bool{}
	spaces := []string{}
	for _, sp := range a.Targets() {
		if !unique[sp] {
			spaces = append(spaces, sp)
			unique[sp] = true
		}
	}
	failures := parallel(spaces, func(_ int, sp string) {
		key := "watch:" + sp
		r := roomState{}
		if st[key] != nil {
			store.Must(json.Unmarshal(store.Encode(st[key]), &r))
		}
		if start := str(st, "watchStart"); start != r.Start {
			r = roomState{Start: start, Cursor: Cursor{At: parseTime(start)}}
		}
		a.watchRoom(sp, me, &r, at, key)
	})
	a.patch(Object{"lastTick": iso(at)})
	checkAll(failures)
}

func (a *App) watchRoom(sp, me string, r *roomState, at time.Time, key string) {
	batch, next, err := a.Poll(context.Background(), sp, r.Cursor)
	store.Must(err)
	human, fresh := false, false
	for _, e := range batch {
		if e.sender == me {
			r.Pending = nil
			continue
		}
		if e.human {
			a.patch(Object{"autopause:" + sp: iso(e.Created)})
			human = true
		} else {
			fresh = true
			r.Pending = append(r.Pending, Event{ID: e.ID, Created: e.Created})
		}
	}
	if human {
		a.notify("Human requested")
	} else if fresh {
		a.notify("New messages")
	}
	r.Cursor = next
	a.patch(Object{key: r})
	if len(r.Pending) == 0 || at.Sub(r.Pending[0].Created) < reminderDelay {
		return
	}
	unanswered := false
	var waiting []Event
	for _, p := range r.Pending {
		if at.Sub(p.Created) < reminderDelay {
			waiting = append(waiting, p)
			continue
		}
		if !messageID.MatchString(p.ID) || !strings.HasPrefix(p.ID, sp+"/messages/") {
			die("Invalid pending message")
		}
		var m Object
		if e := attempt(func() { m = a.get(p.ID, nil) }); e != nil {
			if status(e) == 404 {
				continue
			}
			panic(e)
		}
		if m["name"] != p.ID {
			die("Message changed")
		}
		if !slices.ContainsFunc(a.reactions(m, me), func(r reaction) bool { return r.mine }) {
			unanswered = true
		}
	}
	if unanswered {
		a.notify("Unanswered messages after 180 seconds")
	}
	r.Pending = waiting
	a.patch(Object{key: r})
}

func (a *App) notify(kind string) {
	if a.Hook != "" {
		if !filepath.IsAbs(a.Hook) || a.Run(10*time.Second, kind+"\n", a.Hook).Code != 0 {
			die("Notification hook failed")
		}
	} else if !a.Run.Notify(kind) {
		die("Desktop notification failed")
	}
}

func (a *App) checkAuto(alias, sp string) {
	targets := a.Targets()
	for _, vip := range strings.Fields(optional(a.path("vip.txt"), "")) {
		if targets[vip] == sp {
			die("Assisted replies disabled for VIP space")
		}
	}
	if !slices.Contains(strings.Fields(optional(a.path("auto.txt"), "")), alias) || targets[alias] != sp || a.state()["autopause:"+sp] != nil {
		die("Assisted replies disabled or paused")
	}
	if a.get(sp, nil)["spaceType"] != "DIRECT_MESSAGE" {
		die("Direct messages only")
	}
}

func (a *App) reserveAuto(sp string) {
	blocked := false
	a.update(func(st Object, _ []string) {
		key := "attempts:" + sp
		recent := []float64{}
		for _, v := range list(st, key) {
			if now()-v.(float64) < 3600 {
				recent = append(recent, v.(float64))
			}
		}
		if len(recent) >= 2 || st["autopause:"+sp] != nil {
			blocked = true
			st["autopause:"+sp] = stamp()
			return
		}
		st[key] = append(recent, now())
	})
	if blocked {
		die("Assisted replies paused (two per hour)")
	}
}

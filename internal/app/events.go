package app

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/deadpool-cant-die/gchat/internal/filter"
)

type Event struct {
	sender      string
	human       bool
	ID          string    `json:"id"`
	Created     time.Time `json:"created"`
	Text        string    `json:"text"`
	Attachments int       `json:"attachments"`
}
type Cursor struct {
	At   time.Time       `json:"at"`
	Seen map[string]bool `json:"seen"`
}

func (a *App) Scoped(ctx context.Context) *App {
	b, c := *a, *a.Client
	c.Context = ctx
	b.Client = &c
	b.Allow = ""
	return &b
}

func (a *App) Targets() Query {
	out := Query{}
	t, keys := a.registry()
	for _, k := range keys {
		if v := str(t, k); spaceID.MatchString(v) {
			out[k] = v
		}
	}
	return out
}

// Google uses a strict lower bound. Replay the last timestamp and retain all
// IDs at that instant, including IDs split across pages.
func (a *App) Poll(ctx context.Context, space string, c Cursor) (events []Event, next Cursor, err error) {
	next = c
	failure := attempt(func() {
		if ctx.Err() != nil || !spaceID.MatchString(space) || c.At.IsZero() {
			die("Invalid cursor")
		}
		batch := a.Scoped(ctx).messages(space, c.At.Add(-time.Nanosecond).UTC().Format(time.RFC3339Nano), "", 100, true)
		seen := map[string]bool{}
		for id := range c.Seen {
			seen[id] = true
		}
		next.Seen = seen
		for _, m := range batch {
			if ctx.Err() != nil {
				panic(ctx.Err())
			}
			at, id := parseTime(str(m, "createTime")), str(m, "name")
			if at.Before(next.At) || at.Equal(next.At) && next.Seen[id] {
				continue
			}
			if at.After(next.At) {
				next = Cursor{at, map[string]bool{}}
			}
			next.Seen[id] = true
			body, _ := filter.Allow("").Redact(str(m, "text"))
			events = append(events, Event{ID: id, Created: at, Text: filter.PII(body), Attachments: len(list(m, "attachment")), sender: str(obj(m, "sender"), "name"), human: filter.CallsHuman(str(m, "text"))})
		}
	})
	if failure != nil {
		return nil, c, fmt.Errorf("event poll failed")
	}
	return events, next, nil
}

func (a *App) events(ctx context.Context, x Args) {
	interval := x.num("interval", 30)
	if interval < 5 || interval > 86400 {
		usage("events")
	}
	sp := a.resolve(x.pos(0))
	c := Cursor{At: time.Now()}
	if t := x.val("since"); t != "" {
		c.At = parseTime(since(t))
	}
	a.stream(ctx, sp, c, time.Duration(interval)*time.Second, x.has("once"), os.Stdout)
}

func (a *App) stream(ctx context.Context, sp string, c Cursor, interval time.Duration, once bool, out io.Writer) {
	enc := json.NewEncoder(out)
	for {
		batch, next, err := a.Poll(ctx, sp, c)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			if once {
				panic(err)
			}
			fmt.Fprintln(os.Stderr, "Poll failed. Retrying from last cursor.")
		}
		for _, event := range batch {
			if err := enc.Encode(event); err != nil {
				panic(err)
			}
		}
		if once {
			return
		}
		c = next
		select {
		case <-ctx.Done():
			return
		case <-time.After(interval):
		}
	}
}

// Package alert turns the hub's view of the fleet into notifications: a
// host that stopped answering, a unit that failed, a watched unit that is
// down. A problem is announced once it has lasted a while (a switch
// restarts units, a reboot takes a minute), and again when it clears.
package alert

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/kmboyle/fleet/internal/health"
	"github.com/kmboyle/fleet/internal/hub"
)

// Problem is one thing wrong with a host. Key identifies it across polls.
type Problem struct {
	Key  string
	Text string
}

// Unreachable is the key of a host that stopped answering.
const Unreachable = "unreachable"

// Problems lists what is wrong with a host as of its snapshot. known is
// false while the host doesn't answer: its units are then as last seen,
// and only Unreachable says anything new. stale is how long without an
// answer counts as unreachable.
func Problems(s hub.Snapshot, now time.Time, stale time.Duration) (ps []Problem, known bool) {
	if s.LastSeen.IsZero() || now.Sub(s.LastSeen) > stale {
		text := "not answering"
		if !s.LastSeen.IsZero() {
			text = "not answering since " + s.LastSeen.Local().Format("Jan 2 15:04")
		}
		if s.Err != "" {
			// Just the cause: "connection refused", not the whole Get.
			cause, _, _ := strings.Cut(s.Err, "\n")
			if i := strings.LastIndex(cause, ": "); i >= 0 {
				cause = cause[i+2:]
			}
			text += " (" + cause + ")"
		}
		return []Problem{{Key: Unreachable, Text: text}}, false
	}
	if s.Health == nil {
		return nil, true
	}
	seen := map[string]bool{}
	add := func(u health.Unit, text string) {
		if key := "unit:" + u.Unit; !seen[key] {
			seen[key] = true
			ps = append(ps, Problem{Key: key, Text: text})
		}
	}
	for _, u := range s.Health.Failed {
		add(u, unitText(u))
	}
	for _, u := range s.Health.Watched {
		if !u.OK() {
			add(u, unitText(u))
		}
	}
	return ps, true
}

func unitText(u health.Unit) string {
	switch {
	case u.LoadState == "not-found":
		return u.Unit + " is missing"
	case u.ActiveState == "failed" && u.Result != "" && u.Result != "success":
		return fmt.Sprintf("%s failed (%s)", u.Unit, u.Result)
	case u.SubState != "" && u.SubState != u.ActiveState:
		return fmt.Sprintf("%s is %s (%s)", u.Unit, u.ActiveState, u.SubState)
	}
	return u.Unit + " is " + u.ActiveState
}

// Event is a change to announce: a problem that has lasted long enough,
// or one announced earlier that cleared.
type Event struct {
	Host     string
	Key      string
	Text     string
	Resolved bool
}

type entry struct {
	Text  string    `json:"text"`
	Since time.Time `json:"since"`
	Sent  bool      `json:"sent"`
}

// Tracker remembers each host's problems between observations. With a
// Path, it keeps them in a file, so a restarted hub neither repeats an
// alert nor forgets to say a problem cleared.
type Tracker struct {
	After time.Duration // how long a problem lasts before it's announced
	Path  string        // state file; empty: memory only

	mu    sync.Mutex
	state map[string]map[string]*entry // host -> key -> entry
}

// Load reads the state file, if there is one.
func (t *Tracker) Load() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.state = map[string]map[string]*entry{}
	if t.Path == "" {
		return nil
	}
	b, err := os.ReadFile(t.Path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return json.Unmarshal(b, &t.state)
}

// Observe takes a host's current problems and returns what to announce.
// Call Sent for the events that went out: one that didn't is offered
// again next time (a resolution is not; it's just dropped).
func (t *Tracker) Observe(host string, ps []Problem, known bool, now time.Time) []Event {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.state == nil {
		t.state = map[string]map[string]*entry{}
	}
	cur := t.state[host]
	if cur == nil {
		cur = map[string]*entry{}
		t.state[host] = cur
	}
	var evs []Event
	for _, p := range ps {
		e := cur[p.Key]
		if e == nil {
			e = &entry{Since: now}
			cur[p.Key] = e
		}
		e.Text = p.Text
	}
	keys := make([]string, 0, len(cur))
	for k := range cur {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		e := cur[k]
		if !slices.ContainsFunc(ps, func(p Problem) bool { return p.Key == k }) {
			// Gone. While the host doesn't answer, only Unreachable can
			// be known to be gone.
			if !known && k != Unreachable {
				continue
			}
			if e.Sent {
				evs = append(evs, Event{Host: host, Key: k, Text: e.Text, Resolved: true})
			}
			delete(cur, k)
			continue
		}
		if !e.Sent && now.Sub(e.Since) >= t.After && (known || k == Unreachable) {
			evs = append(evs, Event{Host: host, Key: k, Text: e.Text})
		}
	}
	return evs
}

// Sent marks problems as announced, and saves the state.
func (t *Tracker) Sent(evs []Event) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, ev := range evs {
		if e := t.state[ev.Host][ev.Key]; e != nil && !ev.Resolved {
			e.Sent = true
		}
	}
	return t.save()
}

// Save writes the state file (Observe drops cleared problems).
func (t *Tracker) Save() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.save()
}

func (t *Tracker) save() error {
	if t.Path == "" {
		return nil
	}
	b, err := json.Marshal(t.state)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(t.Path), ".alerts-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), t.Path)
}

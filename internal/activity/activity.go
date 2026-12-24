// Package activity keeps the hub's record of what operators did through
// it: who ran what on which host, and how it ended. The hub records each
// POST it proxies to an agent; for the ones that start a unit (an action,
// a build, a deploy, a switch) it then asks the agent how that run ended.
package activity

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/kmboyle/fleet/internal/action"
	"github.com/kmboyle/fleet/internal/tailnet"
)

// Outcomes. Running is the only one that changes later.
const (
	Running = "running"
	Success = "success"
	Failed  = "failed"
	// Refused: the agent didn't start it (not allowed, bad request, down).
	Refused = "refused"
	// Unknown: the agent can't say how the run ended (it no longer knows
	// the unit, or the run outlived MaxFollow).
	Unknown = "unknown"
)

// Entry is one thing an operator did.
type Entry struct {
	ID   int64  `json:"id"`
	Time int64  `json:"time"` // unix seconds
	Who  string `json:"who"`
	Host string `json:"host"`
	// Kind is action, build, deploy, rollback or blocky.
	Kind string `json:"kind"`
	// Target is the action's name, the ref or revision, the generation,
	// or blocky's "pause 5m" / "resume".
	Target  string `json:"target"`
	Outcome string `json:"outcome"`
	// Detail: systemd's result for a failed run, the agent's reply for a
	// refused one, "rebooted" for a reboot that went through.
	Detail   string `json:"detail,omitempty"`
	Finished int64  `json:"finished,omitempty"`

	// The started unit, for following the run.
	Unit    string `json:"unit,omitempty"`
	Started int64  `json:"started,omitempty"`
	Boot    string `json:"boot,omitempty"`
	// Shutdown: the unit takes the host down, so a new boot is success.
	Shutdown bool `json:"shutdown,omitempty"`
}

// Classify names a POST to an agent's API (the path under the agent's
// root). ok is false for paths that aren't operator actions.
func Classify(path, query string) (kind, target string, ok bool) {
	rest, found := strings.CutPrefix(path, "/api/")
	if !found {
		return "", "", false
	}
	first, arg, _ := strings.Cut(rest, "/")
	switch first {
	case "actions", "rollback", "deploy", "build":
		if arg == "" || strings.Contains(arg, "/") {
			return "", "", false
		}
		kind := map[string]string{"actions": "action", "rollback": "rollback", "deploy": "deploy", "build": "build"}[first]
		return kind, arg, true
	case "blocky":
		switch arg {
		case "pause":
			m := "?"
			for kv := range strings.SplitSeq(query, "&") {
				if v, ok := strings.CutPrefix(kv, "minutes="); ok && v != "" {
					m = v
				}
			}
			return "blocky", "pause " + m + "m", true
		case "resume":
			return "blocky", "resume", true
		}
	}
	return "", "", false
}

// Log is the record, newest last, kept to Max entries.
type Log struct {
	Path string // where to keep it across restarts; "" keeps it in memory
	Max  int    // entries kept; 0 means 500
	// Logf reports a failure to save; nil drops it.
	Logf func(format string, args ...any)

	mu      sync.Mutex
	entries []Entry
	next    int64
}

// Load reads the record kept at Path, if any.
func (l *Log) Load() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.entries = nil
	if l.Path != "" {
		b, err := os.ReadFile(l.Path)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		if err == nil {
			if err := json.Unmarshal(b, &l.entries); err != nil {
				return fmt.Errorf("%s: %w", l.Path, err)
			}
		}
	}
	for _, e := range l.entries {
		l.next = max(l.next, e.ID)
	}
	return nil
}

// Add records e, giving it an ID, and returns it.
func (l *Log) Add(e Entry) Entry {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.next++
	e.ID = l.next
	l.entries = append(l.entries, e)
	if m := orDefault(l.Max, 500); len(l.entries) > m {
		l.entries = slices.Clone(l.entries[len(l.entries)-m:])
	}
	l.save()
	return e
}

// update changes the entry with e's ID, if it's still kept.
func (l *Log) update(e Entry) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for i := range l.entries {
		if l.entries[i].ID == e.ID {
			l.entries[i] = e
			l.save()
			return
		}
	}
}

// Recent returns up to n entries, newest first: all hosts' when host is
// "", else that host's.
func (l *Log) Recent(n int, host string) []Entry {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]Entry, 0, min(n, len(l.entries)))
	for i := len(l.entries) - 1; i >= 0 && len(out) < n; i-- {
		if host == "" || l.entries[i].Host == host {
			out = append(out, l.entries[i])
		}
	}
	return out
}

func (l *Log) running() []Entry {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []Entry
	for _, e := range l.entries {
		if e.Outcome == Running {
			out = append(out, e)
		}
	}
	return out
}

func orDefault(v, def int) int {
	if v <= 0 {
		return def
	}
	return v
}

// save writes the record; the caller holds mu.
func (l *Log) save() {
	if l.Path == "" {
		return
	}
	if err := writeFile(l.Path, l.entries); err != nil && l.Logf != nil {
		l.Logf("activity: %v", err)
	}
}

func writeFile(path string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".activity-*")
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
	return os.Rename(tmp.Name(), path)
}

var shutdownUnit = regexp.MustCompile(`^(reboot|poweroff|halt|kexec|soft-reboot)\.target$`)

// Record wraps the hub's proxy to one host's agent: each operator POST it
// passes is added to the log with the agent's answer. Put it inside the
// operator guard, so the caller is known.
func (l *Log) Record(host string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		kind, target, ok := Classify(r.URL.Path, r.URL.RawQuery)
		if !ok {
			next.ServeHTTP(w, r)
			return
		}
		rec := &recorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)

		e := Entry{Time: time.Now().Unix(), Host: host, Kind: kind, Target: target}
		if id := tailnet.Caller(r.Context()); id != nil {
			e.Who = id.String()
		}
		switch {
		case rec.status < 200 || rec.status > 299:
			e.Outcome, e.Detail, e.Finished = Refused, firstLine(rec.body.String(), rec.status), e.Time
		case kind == "blocky":
			e.Outcome, e.Finished = Success, e.Time
		default:
			var s struct {
				Unit    string `json:"unit"`
				Started int64  `json:"started"`
				Boot    string `json:"boot"`
			}
			if json.Unmarshal(rec.body.Bytes(), &s) != nil || s.Unit == "" {
				e.Outcome, e.Finished = Unknown, e.Time
				break
			}
			e.Outcome, e.Unit, e.Started, e.Boot = Running, s.Unit, s.Started, s.Boot
			e.Shutdown = shutdownUnit.MatchString(s.Unit)
		}
		l.Add(e)
	})
}

func firstLine(body string, status int) string {
	line, _, _ := strings.Cut(strings.TrimSpace(body), "\n")
	if line == "" {
		return http.StatusText(status)
	}
	if len(line) > 200 {
		line = line[:200] + "…"
	}
	return line
}

// recorder keeps the status and the start of the body: an agent's reply
// to a POST is a small JSON object or an error line.
type recorder struct {
	http.ResponseWriter
	status int
	body   bytes.Buffer
}

func (r *recorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

func (r *recorder) Write(b []byte) (int, error) {
	if room := 16<<10 - r.body.Len(); room > 0 {
		r.body.Write(b[:min(len(b), room)])
	}
	return r.ResponseWriter.Write(b)
}

func (r *recorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

// ErrUnknownUnit is what a UnitState func returns when the agent no
// longer knows the unit (404).
var ErrUnknownUnit = errors.New("unit unknown to the agent")

// UnitState asks a host's agent for a unit's state.
type UnitState func(ctx context.Context, host, unit string) (action.State, error)

// MaxFollow is how long a run is followed before it's called unknown.
const MaxFollow = 12 * time.Hour

// Follow asks the agents how running entries ended, every interval, until
// ctx ends.
func (l *Log) Follow(ctx context.Context, state UnitState, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		l.Check(ctx, state, time.Now())
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Check settles the running entries whose run has ended. An agent that
// doesn't answer is asked again next time.
func (l *Log) Check(ctx context.Context, state UnitState, now time.Time) {
	for _, e := range l.running() {
		s, err := state(ctx, e.Host, e.Unit)
		switch {
		case errors.Is(err, ErrUnknownUnit):
			e.Outcome, e.Detail = Unknown, "the agent no longer knows "+e.Unit
		case err != nil:
			if now.Sub(time.Unix(e.Started, 0)) < MaxFollow {
				continue
			}
			e.Outcome, e.Detail = Unknown, "no answer from the host"
		default:
			if !settle(&e, s, now) {
				continue
			}
		}
		e.Finished = now.Unix()
		l.update(e)
	}
}

// settle decides a run's outcome from its unit's state, the way the UI's
// run dialog does; false while it's still going.
func settle(e *Entry, s action.State, now time.Time) bool {
	newBoot := e.Boot != "" && s.Boot != "" && s.Boot != e.Boot
	if e.Shutdown {
		// A shutdown target never reports itself done: the host goes
		// down first. Answering from another boot is how it ends.
		if newBoot {
			e.Outcome, e.Detail = Success, "rebooted"
			return true
		}
	} else if fresh := s.Changed >= e.Started; fresh && (s.ActiveState == "inactive" || s.ActiveState == "failed") {
		if s.ActiveState == "inactive" && (s.Result == "" || s.Result == "success") {
			e.Outcome = Success
		} else {
			e.Outcome, e.Detail = Failed, orStr(s.Result, s.ActiveState)
		}
		return true
	} else if newBoot && !fresh {
		// The host rebooted before the run ended.
		e.Outcome, e.Detail = Failed, "interrupted by a reboot"
		return true
	}
	if now.Sub(time.Unix(e.Started, 0)) >= MaxFollow {
		e.Outcome, e.Detail = Unknown, "still running after "+MaxFollow.String()
		return true
	}
	return false
}

func orStr(v, def string) string {
	if v == "" {
		return def
	}
	return v
}

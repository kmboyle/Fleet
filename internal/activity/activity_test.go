package activity

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/kmboyle/fleet/internal/action"
)

func TestClassify(t *testing.T) {
	for _, c := range []struct {
		path, query, kind, target string
		ok                        bool
	}{
		{"/api/actions/upgrade", "", "action", "upgrade", true},
		{"/api/rollback/207", "", "rollback", "207", true},
		{"/api/build/head", "", "build", "head", true},
		{"/api/deploy/57eb151bb28a", "", "deploy", "57eb151bb28a", true},
		{"/api/blocky/pause", "minutes=5", "blocky", "pause 5m", true},
		{"/api/blocky/resume", "", "blocky", "resume", true},
		{"/api/actions/", "", "", "", false},
		{"/api/actions/a/b", "", "", "", false},
		{"/api/host", "", "", "", false},
		{"/other", "", "", "", false},
	} {
		kind, target, ok := Classify(c.path, c.query)
		if kind != c.kind || target != c.target || ok != c.ok {
			t.Errorf("Classify(%q, %q) = %q, %q, %v", c.path, c.query, kind, target, ok)
		}
	}
}

func TestRecord(t *testing.T) {
	l := &Log{}
	agent := http.NewServeMux()
	agent.HandleFunc("POST /api/actions/reboot", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"unit":"reboot.target","started":100,"boot":"b1"}`))
	})
	agent.HandleFunc("POST /api/actions/nope", func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "no action \"nope\"\nmore", http.StatusNotFound)
	})
	agent.HandleFunc("POST /api/blocky/pause", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"enabled":false}`))
	})
	agent.HandleFunc("POST /api/whatever", func(w http.ResponseWriter, r *http.Request) {})
	h := l.Record("fortress", agent)
	for _, p := range []string{"/api/actions/reboot", "/api/actions/nope", "/api/blocky/pause?minutes=5", "/api/whatever"} {
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, httptest.NewRequest("POST", p, nil))
		if p == "/api/actions/reboot" && rr.Body.String() == "" {
			t.Error("reply not passed through")
		}
	}
	got := l.Recent(10, "")
	if len(got) != 3 {
		t.Fatalf("got %d entries, want 3: %+v", len(got), got)
	}
	blocky, refused, reboot := got[0], got[1], got[2]
	if blocky.Kind != "blocky" || blocky.Target != "pause 5m" || blocky.Outcome != Success {
		t.Errorf("blocky: %+v", blocky)
	}
	if refused.Outcome != Refused || refused.Detail != `no action "nope"` {
		t.Errorf("refused: %+v", refused)
	}
	if reboot.Outcome != Running || reboot.Unit != "reboot.target" || reboot.Started != 100 || reboot.Boot != "b1" || !reboot.Shutdown || reboot.Host != "fortress" {
		t.Errorf("reboot: %+v", reboot)
	}
	if reboot.ID != 1 || blocky.ID != 3 {
		t.Errorf("IDs: %d, %d", reboot.ID, blocky.ID)
	}
}

func TestCheck(t *testing.T) {
	now := time.Unix(1000, 0)
	l := &Log{}
	add := func(target, unit string, started int64) int64 {
		return l.Add(Entry{Kind: "action", Target: target, Unit: unit, Started: started, Boot: "b1",
			Shutdown: shutdownUnit.MatchString(unit), Outcome: Running}).ID
	}
	ok := add("upgrade", "ok.service", 900)
	bad := add("upgrade", "bad.service", 900)
	going := add("upgrade", "going.service", 900)
	old := add("upgrade", "old.service", 900) // last changed before this run
	reboot := add("reboot", "reboot.target", 900)
	rebootWait := add("reboot", "reboot.target2", 900)
	gone := add("deploy", "gone.service", 900)
	down := add("build", "down.service", 900)
	cut := add("build", "cut.service", 900)
	ancient := add("build", "ancient.service", now.Add(-MaxFollow).Unix())

	states := map[string]action.State{
		"ok.service":      {ActiveState: "inactive", Result: "success", Changed: 950, Boot: "b1"},
		"bad.service":     {ActiveState: "failed", Result: "exit-code", Changed: 950, Boot: "b1"},
		"going.service":   {ActiveState: "activating", Changed: 900, Boot: "b1"},
		"old.service":     {ActiveState: "inactive", Result: "success", Changed: 800, Boot: "b1"},
		"reboot.target":   {ActiveState: "active", Changed: 960, Boot: "b2"},
		"reboot.target2":  {ActiveState: "inactive", Changed: 10, Boot: "b1"},
		"cut.service":     {ActiveState: "inactive", Changed: 10, Boot: "b2"},
		"ancient.service": {ActiveState: "activating", Changed: 10, Boot: "b1"},
	}
	// reboot.target2 stands in for a reboot target still on the old boot.
	l.entries[rebootWait-1].Shutdown = true
	state := func(_ context.Context, host, unit string) (action.State, error) {
		switch unit {
		case "gone.service":
			return action.State{}, ErrUnknownUnit
		case "down.service":
			return action.State{}, errors.New("connection refused")
		}
		return states[unit], nil
	}
	l.Check(context.Background(), state, now)

	byID := map[int64]Entry{}
	for _, e := range l.Recent(100, "") {
		byID[e.ID] = e
	}
	for _, c := range []struct {
		id              int64
		outcome, detail string
	}{
		{ok, Success, ""},
		{bad, Failed, "exit-code"},
		{going, Running, ""},
		{old, Running, ""},
		{reboot, Success, "rebooted"},
		{rebootWait, Running, ""},
		{gone, Unknown, "the agent no longer knows gone.service"},
		{down, Running, ""},
		{cut, Failed, "interrupted by a reboot"},
		{ancient, Unknown, "still running after 12h0m0s"},
	} {
		e := byID[c.id]
		if e.Outcome != c.outcome || e.Detail != c.detail {
			t.Errorf("%s (%s): got %q %q, want %q %q", e.Target, e.Unit, e.Outcome, e.Detail, c.outcome, c.detail)
		}
		if (e.Outcome == Running) != (e.Finished == 0) {
			t.Errorf("%s: finished %d with outcome %s", e.Unit, e.Finished, e.Outcome)
		}
	}
}

func TestKeepAndReload(t *testing.T) {
	path := filepath.Join(t.TempDir(), "activity.json")
	l := &Log{Path: path, Max: 3}
	for i := range 5 {
		l.Add(Entry{Target: string(rune('a' + i)), Outcome: Success})
	}
	l2 := &Log{Path: path, Max: 3}
	if err := l2.Load(); err != nil {
		t.Fatal(err)
	}
	got := l2.Recent(10, "")
	if len(got) != 3 || got[0].Target != "e" || got[2].Target != "c" {
		t.Fatalf("reloaded %+v", got)
	}
	// IDs go on from the kept ones, not from 1.
	if e := l2.Add(Entry{}); e.ID != 6 {
		t.Errorf("next ID %d, want 6", e.ID)
	}
	// No file yet is an empty log.
	if err := (&Log{Path: filepath.Join(t.TempDir(), "none.json")}).Load(); err != nil {
		t.Error(err)
	}
}

func TestRecentByHost(t *testing.T) {
	l := &Log{}
	for _, h := range []string{"a", "b", "a", "b", "a"} {
		l.Add(Entry{Host: h})
	}
	got := l.Recent(2, "a")
	if len(got) != 2 || got[0].ID != 5 || got[1].ID != 3 {
		t.Errorf("Recent(2, a) = %+v", got)
	}
	if got := l.Recent(10, "b"); len(got) != 2 {
		t.Errorf("Recent(10, b): %d entries", len(got))
	}
	if got := l.Recent(10, "c"); len(got) != 0 {
		t.Errorf("Recent(10, c): %d entries", len(got))
	}
}

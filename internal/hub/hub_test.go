package hub

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kmboyle/fleet/internal/flakelock"
	"github.com/kmboyle/fleet/internal/nixos"
)

// testdata/fortress plays an agent: a failed upgrade, nixpkgs ahead of its
// lock, and a reboot pending for a new kernel.
func stubAgent(t *testing.T) *httptest.Server {
	srv := httptest.NewServer(http.FileServer(http.Dir("testdata/fortress")))
	t.Cleanup(srv.Close)
	return srv
}

func TestPoll(t *testing.T) {
	srv := stubAgent(t)
	h := New([]Target{{Name: "fortress", URL: srv.URL}})
	h.PollAll(context.Background())

	s := h.Snapshots()["fortress"]
	if s.Err != "" || s.Host == nil || s.Upgrade == nil || len(s.Inputs) == 0 {
		t.Fatalf("poll: %+v", s)
	}
	if s.Health == nil || len(s.Health.Failed) != 1 || s.Health.Watched[0].Unit != "blocky.service" {
		t.Errorf("health: %+v", s.Health)
	}
	if f := Summarize(h.Targets, h.Snapshots(), nil); f.Hosts[0].Health != s.Health {
		t.Errorf("summary health: %+v", f.Hosts[0].Health)
	}
	seen := s.LastSeen

	// Offline: the last good answers stay, with the error.
	srv.Close()
	h.PollAll(context.Background())
	s = h.Snapshots()["fortress"]
	if s.Err == "" || s.Host == nil || !s.LastSeen.Equal(seen) {
		t.Fatalf("after going offline: %+v", s)
	}

	f := Summarize(h.Targets, h.Snapshots(), nil)
	got := f.Hosts[0]
	if got.Reachable || got.LastSeen != seen.Unix() || got.Hostname != "fortress" {
		t.Errorf("stale host: %+v", got)
	}
}

func TestSummarize(t *testing.T) {
	srv := stubAgent(t)
	h := New([]Target{{Name: "fortress", URL: srv.URL}})
	h.PollAll(context.Background())
	snaps := h.Snapshots()

	desktop := &nixos.Host{
		Hostname: "kbznixhypr",
		Running:  nixos.System{Path: "/nix/store/a-sys", NixosVersion: "26.11.20261023.3ec6363", Kernel: "6.18.58", ConfigRev: "a9eae39f262afe950b26e5b028e8ca199bc117f5", ConfigDirty: true, ConfigRevCount: 10},
		Booted:   nixos.System{Path: "/nix/store/a-sys", Kernel: "6.18.58"},
		Generations: []nixos.Generation{
			{Number: 447, Created: 100, System: nixos.System{Path: "/nix/store/old"}},
			{Number: 448, Created: 200, System: nixos.System{Path: "/nix/store/a-sys"}, Running: true},
		},
	}
	snaps["desktop"] = Snapshot{Host: desktop, LastSeen: time.Unix(1797000000, 0)}
	snaps["devbox"] = Snapshot{Err: "connection refused"}
	targets := []Target{{Name: "desktop"}, {Name: "fortress"}, {Name: "devbox"}}

	// The reference lock is ahead of the desktop but behind fortress.
	lock := []flakelock.Input{{Name: "nixpkgs", Rev: "b0c1a2f9e8d7", LastModified: time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC).Unix()}}
	f := Summarize(targets, snaps, lock)

	if f.Newest == nil || *f.Newest != (Nixpkgs{Rev: "9fa1c2e", Date: "2026-12-09", Host: "fortress"}) {
		t.Errorf("newest: %+v", f.Newest)
	}
	if f.Lock == nil || *f.Lock != (Nixpkgs{Rev: "b0c1a2f", Date: "2026-11-20"}) {
		t.Errorf("lock: %+v", f.Lock)
	}
	if d := f.Hosts[0]; d.ConfigRev != "a9eae39f262afe950b26e5b028e8ca199bc117f5" || !d.ConfigDirty {
		t.Errorf("config: %q dirty=%v", d.ConfigRev, d.ConfigDirty)
	}
	if names := []string{f.Hosts[0].Name, f.Hosts[1].Name, f.Hosts[2].Name}; !slices.Equal(names, []string{"desktop", "fortress", "devbox"}) {
		t.Errorf("order: %v", names)
	}

	d := f.Hosts[0]
	if !d.Reachable || d.Generation != 448 || d.GenerationCreated != 200 || d.Generations != 2 || d.RebootPending {
		t.Errorf("desktop: %+v", d)
	}
	if !slices.Equal(d.Behind, []string{"fleet", "lock"}) {
		t.Errorf("desktop behind: %v", d.Behind)
	}

	fo := f.Hosts[1]
	if !fo.RebootPending || !fo.KernelChanged || fo.Generation != 91 || len(fo.Behind) != 0 {
		t.Errorf("fortress: %+v", fo)
	}
	if fo.Locked == nil || fo.Locked.Rev != "3ec6363" || fo.Locked.Date != "2026-10-23" {
		t.Errorf("fortress locked: %+v", fo.Locked)
	}
	if u := fo.Upgrade; u == nil || u.Last == nil || u.Last.Result != "exit-code" || *u.Last.ExitStatus != 1 {
		t.Errorf("fortress upgrade: %+v", fo.Upgrade)
	}

	// Fortress built a newer commit than it runs; it numbers its running
	// commit through its build of it, the desktop through its own record.
	if c := f.Config; c == nil || *c != (ConfigCommit{Rev: strings.Repeat("c", 40), RevCount: 14, Committed: 1797900000, Host: "fortress"}) {
		t.Errorf("config: %+v", f.Config)
	}
	if b := d.ConfigBehind; b == nil || *b != 4 {
		t.Errorf("desktop config behind: %v", b)
	}
	if b := fo.ConfigBehind; b == nil || *b != 2 {
		t.Errorf("fortress config behind: %v", b)
	}

	dev := f.Hosts[2]
	if dev.ConfigBehind != nil {
		t.Errorf("devbox config behind: %v", *dev.ConfigBehind)
	}
	if dev.Reachable || dev.LastSeen != 0 || dev.Nixpkgs != nil || dev.Error == "" || dev.Behind == nil {
		t.Errorf("devbox: %+v", dev)
	}
}

func TestRunningNixpkgs(t *testing.T) {
	tests := []struct {
		version string
		want    *Nixpkgs
	}{
		{"26.11.20261023.3ec6363", &Nixpkgs{Rev: "3ec6363", Date: "2026-10-23"}},
		{"26.11pre-git", nil},
		{"", nil},
	}
	for _, tt := range tests {
		got := runningNixpkgs(tt.version)
		if (got == nil) != (tt.want == nil) || got != nil && *got != *tt.want {
			t.Errorf("%q: got %+v, want %+v", tt.version, got, tt.want)
		}
	}
}

func TestParseTarget(t *testing.T) {
	got, err := ParseTarget("fortress=http://100.1.2.3:8087/")
	if err != nil || got != (Target{Name: "fortress", URL: "http://100.1.2.3:8087"}) {
		t.Errorf("got %+v, %v", got, err)
	}
	for _, bad := range []string{"fortress", "=http://x", "fortress=", "a/b=http://x"} {
		if _, err := ParseTarget(bad); err == nil {
			t.Errorf("%q: want an error", bad)
		}
	}
}

// An agent that isn't up yet when the hub starts is asked again within
// Retry, not a whole interval later.
func TestRunRetriesSoon(t *testing.T) {
	defer func(r time.Duration) { Retry = r }(Retry)
	Retry = 20 * time.Millisecond

	files := http.FileServer(http.Dir("testdata/fortress"))
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/host" && calls.Add(1) == 1 {
			http.Error(w, "starting", http.StatusBadGateway)
			return
		}
		files.ServeHTTP(w, r)
	}))
	defer srv.Close()

	h := New([]Target{{Name: "fortress", URL: srv.URL}})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { h.Run(ctx, time.Hour); close(done) }()
	defer func() { cancel(); <-done }()

	deadline := time.Now().Add(2 * time.Second)
	for {
		if s := h.Snapshots()["fortress"]; s.Host != nil && s.Err == "" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("still failed after %d calls: %+v", calls.Load(), h.Snapshots()["fortress"])
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// An agent from before /api/health: no health, and no error for it.
func TestPollOldAgent(t *testing.T) {
	files := http.FileServer(http.Dir("testdata/fortress"))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/health" {
			http.NotFound(w, r)
			return
		}
		files.ServeHTTP(w, r)
	}))
	defer srv.Close()
	h := New([]Target{{Name: "fortress", URL: srv.URL}})
	h.PollAll(context.Background())
	if s := h.Snapshots()["fortress"]; s.Err != "" || s.Host == nil || s.Health != nil {
		t.Fatalf("%+v", s)
	}
}

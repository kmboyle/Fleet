// Package hub polls Fleet agents and sums up the fleet: which hosts are
// reachable, which are behind, and how their unattended upgrades went.
//
// It keeps each agent's last good answers, so a host that goes offline
// shows as stale rather than disappearing.
package hub

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/kmboyle/fleet/internal/deploy"
	"github.com/kmboyle/fleet/internal/flakelock"
	"github.com/kmboyle/fleet/internal/nixos"
	"github.com/kmboyle/fleet/internal/upgrade"
)

// Target is an agent to poll.
type Target struct {
	Name string // shown in the UI and used in /api/hosts/{name}
	URL  string // the agent's base URL: http://100.64.0.1:8087
}

// ParseTarget reads a -host flag: name=url.
func ParseTarget(s string) (Target, error) {
	name, url, ok := strings.Cut(s, "=")
	if !ok || name == "" || url == "" || strings.ContainsAny(name, "/?#") {
		return Target{}, fmt.Errorf("bad host %q: want name=url", s)
	}
	return Target{Name: name, URL: strings.TrimRight(url, "/")}, nil
}

// Snapshot is what the hub last heard from an agent.
type Snapshot struct {
	Host    *nixos.Host
	Inputs  []flakelock.Input
	Upgrade *upgrade.Status
	// Builds is the host's finished configuration builds (empty with
	// deploys off).
	Builds []deploy.Build
	// LastSeen is when /api/host last answered; zero if it never has.
	LastSeen time.Time
	// Err is why the latest poll failed; empty when it succeeded.
	Err string
}

type Hub struct {
	Targets []Target
	Client  *http.Client

	mu    sync.Mutex
	snaps map[string]*Snapshot
}

func New(targets []Target) *Hub {
	h := &Hub{
		Targets: targets,
		Client:  &http.Client{Timeout: 15 * time.Second},
		snaps:   map[string]*Snapshot{},
	}
	for _, t := range targets {
		h.snaps[t.Name] = &Snapshot{}
	}
	return h
}

// Run polls every agent now and then once per interval until ctx ends.
func (h *Hub) Run(ctx context.Context, interval time.Duration) {
	tick := time.NewTicker(interval)
	defer tick.Stop()
	for {
		h.PollAll(ctx)
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

func (h *Hub) PollAll(ctx context.Context) {
	var wg sync.WaitGroup
	for _, t := range h.Targets {
		wg.Go(func() { h.poll(ctx, t) })
	}
	wg.Wait()
}

// poll asks one agent for its host, inputs, upgrade status and builds. Each answer
// replaces the last only when it arrives intact.
func (h *Hub) poll(ctx context.Context, t Target) {
	var (
		host    nixos.Host
		inputs  []flakelock.Input
		upg     upgrade.Status
		builds  []deploy.Build
		hostErr error
		inErr   error
		upErr   error
		buErr   error
		wg      sync.WaitGroup
	)
	wg.Go(func() { hostErr = h.get(ctx, t.URL+"/api/host", &host) })
	wg.Go(func() { inErr = h.get(ctx, t.URL+"/api/inputs", &inputs) })
	wg.Go(func() { upErr = h.get(ctx, t.URL+"/api/upgrade", &upg) })
	wg.Go(func() { buErr = h.get(ctx, t.URL+"/api/builds", &builds) })
	wg.Wait()

	h.mu.Lock()
	defer h.mu.Unlock()
	s := h.snaps[t.Name]
	s.Err = ""
	if hostErr != nil {
		s.Err = hostErr.Error()
		return
	}
	s.Host, s.LastSeen = &host, time.Now()
	if inErr == nil {
		s.Inputs = inputs
	}
	if upErr == nil {
		s.Upgrade = &upg
	}
	if buErr == nil {
		s.Builds = builds
	}
	if err := errors.Join(inErr, upErr, buErr); err != nil {
		s.Err = err.Error()
	}
}

func (h *Hub) get(ctx context.Context, url string, v any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := h.Client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: %s", url, resp.Status)
	}
	if err := json.NewDecoder(resp.Body).Decode(v); err != nil {
		return fmt.Errorf("%s: %w", url, err)
	}
	return nil
}

// Snapshots copies what the hub knows, keyed by target name.
func (h *Hub) Snapshots() map[string]Snapshot {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make(map[string]Snapshot, len(h.snaps))
	for name, s := range h.snaps {
		out[name] = *s
	}
	return out
}

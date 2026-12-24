// Command fleet-agent reports what a NixOS host is running: its
// generations, what changed between them, and how old its flake inputs are.
//
//	fleet-agent [-addr localhost:8087] [-flake-lock path] [-cache-dir dir] [-ui dir]
//	            [-actions file] [-rollback] [-deploy-dir dir] [-operator name ...]
//	            [-watch unit ...] [-blocky http://127.0.0.1:4000]
//
//	GET /api/host                 hostname, running and booted systems, generations
//	GET /api/sizes                closure size of every generation, and of the booted system
//	GET /api/diff?from=447&to=448 package changes; from/to: a number, running, booted,
//	                              or build:<rev>
//	GET /api/inputs               the flake's direct inputs (needs -flake-lock)
//	GET /api/upgrade              the last unattended upgrade and the next one
//	GET /api/whoami               the caller's tailnet identity, and whether it's an operator
//	GET /api/actions              the actions this host allows, and their units' state
//	GET /api/unit?unit=u          an action unit's state (rollbacks' and deploys' too)
//	GET /api/builds               systems built from the configuration's revisions (needs -deploy-dir)
//	GET /api/log?unit=u&since=t   an action unit's journal, as server-sent events
//	GET /api/health               failed units, and the state of the watched ones (-watch)
//	GET /api/blocky               whether blocky's DNS blocking is on (needs -blocky)
//
// Operators only (-operator: a Tailscale login, machine name or tag):
//
//	POST /api/actions/{name}          start the action's unit
//	POST /api/rollback/{generation}   switch to that generation (needs -rollback)
//	POST /api/build/{ref}             build the configuration at a revision, or "head" (needs -deploy-dir)
//	POST /api/deploy/{rev}            switch to that revision's build (needs -deploy-dir)
//	POST /api/blocky/pause?minutes=5  turn DNS blocking off for 1–60 minutes (needs -blocky)
//	POST /api/blocky/resume           turn it back on now (needs -blocky)
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kmboyle/fleet/internal/action"
	"github.com/kmboyle/fleet/internal/blocky"
	"github.com/kmboyle/fleet/internal/deploy"
	"github.com/kmboyle/fleet/internal/diff"
	"github.com/kmboyle/fleet/internal/flakelock"
	"github.com/kmboyle/fleet/internal/health"
	"github.com/kmboyle/fleet/internal/nixos"
	"github.com/kmboyle/fleet/internal/serve"
	"github.com/kmboyle/fleet/internal/store"
	"github.com/kmboyle/fleet/internal/tailnet"
	"github.com/kmboyle/fleet/internal/upgrade"
)

func main() {
	log.SetFlags(0)
	log.SetPrefix("fleet-agent: ")
	addr := flag.String("addr", "localhost:8087", "listen address")
	lock := flag.String("flake-lock", "", "the host's flake.lock, for input ages")
	cache := flag.String("cache-dir", "", "keep closures here across restarts (empty: memory only)")
	ui := flag.String("ui", "", "built UI to serve at / (empty: API only)")
	actionsFile := flag.String("actions", "", "the actions this host allows, as JSON (from the NixOS module)")
	rollback := flag.Bool("rollback", false, "allow switching generations through fleet-switch@")
	deployDir := flag.String("deploy-dir", "", "where fleet-build@ leaves its builds; allows building and deploying them (empty: off)")
	blockyURL := flag.String("blocky", "", "blocky's HTTP API, to show and pause DNS blocking (empty: off)")
	socket := flag.String("tailscale-socket", tailnet.DefaultSocket, "tailscaled's socket, to tell who is calling")
	var operators []string
	flag.Func("operator", "a Tailscale login, machine name or tag that may run actions (repeatable)", func(s string) error {
		operators = append(operators, s)
		return nil
	})
	var watch []string
	flag.Func("watch", "a systemd unit to report the state of in /api/health (repeatable)", func(s string) error {
		watch = append(watch, s)
		return nil
	})
	flag.Parse()

	s := store.New(*cache)
	if err := s.Prune("/nix/store"); err != nil {
		log.Print(err)
	}
	a := &agent{store: s, flakeLock: *lock, rollback: *rollback, deployDir: *deployDir, watch: watch}
	if *blockyURL != "" {
		a.blocky = blocky.New(*blockyURL)
	}
	if *actionsFile != "" {
		var err error
		if a.actions, err = action.Load(*actionsFile); err != nil {
			log.Fatal(err)
		}
	}
	if (len(a.actions) > 0 || a.rollback || a.deployDir != "") && len(operators) == 0 {
		log.Print("actions are off: no -operator")
	}
	ts := tailnet.New(*socket)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/host", a.host)
	mux.HandleFunc("GET /api/sizes", a.sizes)
	mux.HandleFunc("GET /api/diff", a.diff)
	mux.HandleFunc("GET /api/packages", a.packages)
	mux.HandleFunc("GET /api/inputs", a.inputs)
	mux.HandleFunc("GET /api/upgrade", a.upgrade)
	mux.HandleFunc("GET /api/whoami", ts.WhoAmI(operators))
	mux.HandleFunc("GET /api/actions", a.listActions)
	mux.HandleFunc("GET /api/unit", a.unit)
	mux.HandleFunc("GET /api/log", a.log)
	mux.HandleFunc("GET /api/builds", a.builds)
	mux.HandleFunc("GET /api/health", a.health)
	mux.HandleFunc("GET /api/blocky", a.blockyStatus)
	mux.Handle("POST /api/actions/{name}", ts.Guard(operators, http.HandlerFunc(a.runAction)))
	mux.Handle("POST /api/rollback/{generation}", ts.Guard(operators, http.HandlerFunc(a.switchTo)))
	mux.Handle("POST /api/build/{ref}", ts.Guard(operators, http.HandlerFunc(a.build)))
	mux.Handle("POST /api/deploy/{rev}", ts.Guard(operators, http.HandlerFunc(a.deploy)))
	mux.Handle("POST /api/blocky/pause", ts.Guard(operators, http.HandlerFunc(a.blockyPause)))
	mux.Handle("POST /api/blocky/resume", ts.Guard(operators, http.HandlerFunc(a.blockyResume)))
	if *ui != "" {
		mux.Handle("/", http.FileServer(http.Dir(*ui)))
	}

	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("listening on http://%s", ln.Addr())
	if err := serve.Serve(ln, mux); err != nil {
		log.Fatal(err)
	}
	log.Print("stopped")
}

type agent struct {
	store     *store.Store
	flakeLock string
	actions   map[string]action.Action
	rollback  bool
	deployDir string
	watch     []string
	blocky    *blocky.Client
}

func (a *agent) blockyStatus(w http.ResponseWriter, r *http.Request) {
	if a.blocky == nil {
		http.Error(w, "no blocky on this host", http.StatusNotFound)
		return
	}
	s, err := a.blocky.Status(r.Context())
	if err != nil {
		// Blocky down is worth saying as it is: the page shows it.
		log.Print(err)
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	reply(w, s)
}

func (a *agent) blockyPause(w http.ResponseWriter, r *http.Request) {
	if a.blocky == nil {
		http.Error(w, "no blocky on this host", http.StatusNotFound)
		return
	}
	m, err := strconv.Atoi(r.URL.Query().Get("minutes"))
	d := time.Duration(m) * time.Minute
	if err != nil || d < blocky.MinPause || d > blocky.MaxPause {
		http.Error(w, fmt.Sprintf("minutes must be %d to %d", int(blocky.MinPause.Minutes()), int(blocky.MaxPause.Minutes())), http.StatusBadRequest)
		return
	}
	log.Printf("pause DNS blocking for %v: %s", d, caller(r))
	a.blockyDo(w, r, func() error { return a.blocky.Pause(r.Context(), d) })
}

func (a *agent) blockyResume(w http.ResponseWriter, r *http.Request) {
	if a.blocky == nil {
		http.Error(w, "no blocky on this host", http.StatusNotFound)
		return
	}
	log.Printf("resume DNS blocking: %s", caller(r))
	a.blockyDo(w, r, func() error { return a.blocky.Resume(r.Context()) })
}

// blockyDo runs a change and replies with the status after it.
func (a *agent) blockyDo(w http.ResponseWriter, r *http.Request, change func() error) {
	if err := change(); err != nil {
		log.Print(err)
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	a.blockyStatus(w, r)
}

func (a *agent) health(w http.ResponseWriter, r *http.Request) {
	h, err := health.Check(r.Context(), a.watch)
	if err != nil {
		fail(w, err)
		return
	}
	reply(w, h)
}

func (a *agent) host(w http.ResponseWriter, r *http.Request) {
	h, err := nixos.Read(nixos.Default)
	if err != nil {
		fail(w, err)
		return
	}
	reply(w, h)
}

func (a *agent) sizes(w http.ResponseWriter, r *http.Request) {
	h, err := nixos.Read(nixos.Default)
	if err != nil {
		fail(w, err)
		return
	}
	targets := map[string]string{}
	for _, g := range h.Generations {
		targets[strconv.Itoa(g.Number)] = g.Path
	}
	if h.Booted.Path != "" {
		targets["booted"] = h.Booted.Path
	}

	// A few at a time: each is a `nix path-info -r` over thousands of paths.
	sizes := map[string]int64{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, 3)
	var firstErr error
	for key, path := range targets {
		wg.Go(func() {
			sem <- struct{}{}
			defer func() { <-sem }()
			c, err := a.store.Closure(r.Context(), path)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				if firstErr == nil {
					firstErr = err
				}
				return
			}
			sizes[key] = c.Size()
		})
	}
	wg.Wait()
	if firstErr != nil {
		fail(w, firstErr)
		return
	}
	reply(w, sizes)
}

func (a *agent) diff(w http.ResponseWriter, r *http.Request) {
	h, err := nixos.Read(nixos.Default)
	if err != nil {
		fail(w, err)
		return
	}
	from, err := a.resolve(h, r.URL.Query().Get("from"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	to, err := a.resolve(h, r.URL.Query().Get("to"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	a1, err := a.store.Closure(r.Context(), from)
	if err != nil {
		fail(w, err)
		return
	}
	a2, err := a.store.Closure(r.Context(), to)
	if err != nil {
		fail(w, err)
		return
	}
	reply(w, diff.Compute(a1, a2))
}

// packages lists the name/version pairs in a system's closure (?of=, a
// selector like /api/diff's; default "running"), for the hub's CVE scan.
func (a *agent) packages(w http.ResponseWriter, r *http.Request) {
	h, err := nixos.Read(nixos.Default)
	if err != nil {
		fail(w, err)
		return
	}
	sel := r.URL.Query().Get("of")
	if sel == "" {
		sel = "running"
	}
	path, err := a.resolve(h, sel)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	c, err := a.store.Closure(r.Context(), path)
	if err != nil {
		fail(w, err)
		return
	}
	reply(w, struct {
		Path     string       `json:"path"`
		Packages []store.Name `json:"packages"`
	}{path, c.Packages()})
}

// resolve is Host.Resolve, plus "build:<rev>" for a deploy's build.
func (a *agent) resolve(h *nixos.Host, sel string) (string, error) {
	rev, ok := strings.CutPrefix(sel, "build:")
	if !ok {
		return h.Resolve(sel)
	}
	if a.deployDir == "" {
		return "", errors.New("deploys are off on this host")
	}
	b, err := deploy.Get(a.deployDir, rev)
	if err != nil {
		return "", fmt.Errorf("no build of %q", rev)
	}
	return b.Path, nil
}

func (a *agent) inputs(w http.ResponseWriter, r *http.Request) {
	if a.flakeLock == "" {
		reply(w, []flakelock.Input{})
		return
	}
	f, err := os.Open(filepath.Clean(a.flakeLock))
	if errors.Is(err, fs.ErrNotExist) {
		http.Error(w, "flake.lock not found: "+a.flakeLock, http.StatusNotFound)
		return
	}
	if err != nil {
		fail(w, err)
		return
	}
	defer f.Close()
	in, err := flakelock.Parse(f)
	if err != nil {
		fail(w, err)
		return
	}
	reply(w, in)
}

func (a *agent) upgrade(w http.ResponseWriter, r *http.Request) {
	s, err := upgrade.Read(r.Context())
	if err != nil {
		fail(w, err)
		return
	}
	reply(w, s)
}

type actionInfo struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Unit        string `json:"unit"`
	action.State
}

func (a *agent) listActions(w http.ResponseWriter, r *http.Request) {
	out := struct {
		Actions  []actionInfo `json:"actions"`
		Rollback bool         `json:"rollback"`
		Deploy   bool         `json:"deploy"`
	}{Actions: []actionInfo{}, Rollback: a.rollback, Deploy: a.deployDir != ""}
	for name, act := range a.actions {
		st, err := action.Status(r.Context(), act.Unit)
		if err != nil {
			fail(w, err)
			return
		}
		out.Actions = append(out.Actions, actionInfo{name, act.Description, act.Unit, st})
	}
	slices.SortFunc(out.Actions, func(x, y actionInfo) int { return strings.Compare(x.Name, y.Name) })
	reply(w, out)
}

func (a *agent) runAction(w http.ResponseWriter, r *http.Request) {
	act, ok := a.actions[r.PathValue("name")]
	if !ok {
		http.Error(w, "no such action", http.StatusNotFound)
		return
	}
	a.start(w, r, act.Unit)
}

func (a *agent) switchTo(w http.ResponseWriter, r *http.Request) {
	if !a.rollback {
		http.Error(w, "rollback is off on this host", http.StatusNotFound)
		return
	}
	n, err := strconv.Atoi(r.PathValue("generation"))
	if err != nil {
		http.Error(w, "bad generation", http.StatusBadRequest)
		return
	}
	h, err := nixos.Read(nixos.Default)
	if err != nil {
		fail(w, err)
		return
	}
	if !slices.ContainsFunc(h.Generations, func(g nixos.Generation) bool { return g.Number == n }) {
		http.Error(w, "no such generation", http.StatusNotFound)
		return
	}
	a.start(w, r, action.SwitchUnit(n))
}

func (a *agent) builds(w http.ResponseWriter, r *http.Request) {
	if a.deployDir == "" {
		reply(w, []deploy.Build{})
		return
	}
	b, err := deploy.List(a.deployDir)
	if err != nil {
		fail(w, err)
		return
	}
	reply(w, b)
}

func (a *agent) build(w http.ResponseWriter, r *http.Request) {
	if a.deployDir == "" {
		http.Error(w, "deploys are off on this host", http.StatusNotFound)
		return
	}
	ref := r.PathValue("ref")
	if ref != "head" && !deploy.ValidRev(ref) {
		http.Error(w, "ref must be head or a full git revision", http.StatusBadRequest)
		return
	}
	a.start(w, r, deploy.BuildUnit(ref))
}

func (a *agent) deploy(w http.ResponseWriter, r *http.Request) {
	if a.deployDir == "" {
		http.Error(w, "deploys are off on this host", http.StatusNotFound)
		return
	}
	rev := r.PathValue("rev")
	if !deploy.ValidRev(rev) {
		http.Error(w, "bad revision", http.StatusBadRequest)
		return
	}
	if _, err := deploy.Get(a.deployDir, rev); err != nil {
		http.Error(w, "no build of that revision", http.StatusNotFound)
		return
	}
	a.start(w, r, deploy.DeployUnit(rev))
}

// start logs who asked, then starts the unit.
func (a *agent) start(w http.ResponseWriter, r *http.Request, unit string) {
	log.Printf("start %s: %s", unit, caller(r))
	started, boot := time.Now().Unix(), action.BootID()
	if err := action.Start(r.Context(), unit); err != nil {
		// Only operators get here, and systemd's reason is what they need.
		log.Print(err)
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
	json.NewEncoder(w).Encode(map[string]any{"unit": unit, "started": started, "boot": boot})
}

// caller is who asked, and through a hub on whose behalf: the hub's
// word, logged and not trusted.
func caller(r *http.Request) string {
	who := tailnet.Caller(r.Context()).String()
	if via := r.Header.Get("X-Fleet-Operator"); via != "" {
		who += " for " + via
	}
	return who
}

// unit reports the state of a unit Fleet may start, for following a run
// that has no action entry (a rollback's fleet-switch@).
func (a *agent) unit(w http.ResponseWriter, r *http.Request) {
	unit := r.URL.Query().Get("unit")
	if !a.known(unit) {
		http.Error(w, "not an action's unit", http.StatusNotFound)
		return
	}
	st, err := action.Status(r.Context(), unit)
	if err != nil {
		fail(w, err)
		return
	}
	reply(w, st)
}

// log streams the journal of a unit Fleet may start; other units' logs
// stay private to the host.
func (a *agent) log(w http.ResponseWriter, r *http.Request) {
	unit := r.URL.Query().Get("unit")
	if !a.known(unit) {
		http.Error(w, "not an action's unit", http.StatusNotFound)
		return
	}
	var since int64
	if v := r.URL.Query().Get("since"); v != "" {
		var err error
		if since, err = strconv.ParseInt(v, 10, 64); err != nil {
			http.Error(w, "bad since", http.StatusBadRequest)
			return
		}
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	if err := action.Follow(r.Context(), w, http.NewResponseController(w).Flush, unit, since); err != nil {
		log.Print(err)
	}
}

// known says whether a unit's state and log may be read: declared
// actions' units and Fleet's own.
func (a *agent) known(unit string) bool {
	for _, act := range a.actions {
		if act.Unit == unit {
			return true
		}
	}
	// Fleet's own units stay readable with their feature off: a switch to
	// a generation configured without it must still let the hub follow the
	// run that switched to it. Starting them is gated elsewhere.
	if deploy.Unit(unit) {
		return true
	}
	n, ok := strings.CutPrefix(unit, "fleet-switch@")
	if !ok {
		return false
	}
	n, ok = strings.CutSuffix(n, ".service")
	g, err := strconv.Atoi(n)
	return ok && err == nil && g > 0 && action.SwitchUnit(g) == unit
}

func reply(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(v); err != nil {
		log.Print(err)
	}
}

func fail(w http.ResponseWriter, err error) {
	log.Print(err)
	http.Error(w, "internal error", http.StatusInternalServerError)
}

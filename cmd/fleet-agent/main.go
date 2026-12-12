// Command fleet-agent reports what a NixOS host is running: its
// generations, what changed between them, and how old its flake inputs are.
//
//	fleet-agent [-addr localhost:8087] [-flake-lock path] [-cache-dir dir] [-ui dir]
//
//	GET /api/host                 hostname, running and booted systems, generations
//	GET /api/sizes                closure size of every generation, and of the booted system
//	GET /api/diff?from=447&to=448 package changes; from/to: a number, running, or booted
//	GET /api/inputs               the flake's direct inputs (needs -flake-lock)
//	GET /api/upgrade              the last unattended upgrade and the next one
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"sync"

	"github.com/kmboyle/fleet/internal/diff"
	"github.com/kmboyle/fleet/internal/flakelock"
	"github.com/kmboyle/fleet/internal/nixos"
	"github.com/kmboyle/fleet/internal/store"
	"github.com/kmboyle/fleet/internal/upgrade"
)

func main() {
	log.SetFlags(0)
	log.SetPrefix("fleet-agent: ")
	addr := flag.String("addr", "localhost:8087", "listen address")
	lock := flag.String("flake-lock", "", "the host's flake.lock, for input ages")
	cache := flag.String("cache-dir", "", "keep closures here across restarts (empty: memory only)")
	ui := flag.String("ui", "", "built UI to serve at / (empty: API only)")
	flag.Parse()

	s := store.New(*cache)
	if err := s.Prune("/nix/store"); err != nil {
		log.Print(err)
	}
	a := &agent{store: s, flakeLock: *lock}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/host", a.host)
	mux.HandleFunc("GET /api/sizes", a.sizes)
	mux.HandleFunc("GET /api/diff", a.diff)
	mux.HandleFunc("GET /api/inputs", a.inputs)
	mux.HandleFunc("GET /api/upgrade", a.upgrade)
	if *ui != "" {
		mux.Handle("/", http.FileServer(http.Dir(*ui)))
	}

	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("listening on http://%s", ln.Addr())
	log.Fatal(http.Serve(ln, mux))
}

type agent struct {
	store     *store.Store
	flakeLock string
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
	from, err := h.Resolve(r.URL.Query().Get("from"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	to, err := h.Resolve(r.URL.Query().Get("to"))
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

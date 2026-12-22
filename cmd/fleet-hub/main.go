// Command fleet-hub polls Fleet agents and serves one page for the fleet.
//
//	fleet-hub -host name=url [-host name=url ...] [-addr localhost:8088]
//	          [-flake-lock path] [-interval 1m] [-ui dir] [-operator name ...]
//
//	GET  /api/fleet               every host: reachable, generation, nixpkgs,
//	                              reboot pending, last upgrade, behind
//	GET  /api/whoami              the caller's tailnet identity, and whether it's an operator
//	GET  /api/hosts/{name}/api/…  proxied to that host's agent
//	POST /api/hosts/{name}/api/…  proxied too, for operators only (-operator: a
//	                              Tailscale login, machine name or tag)
//
// The agent sees the hub as the caller, so it has to list the hub (or its
// owner) among its own operators. The hub names the operator it acted for
// in X-Fleet-Operator, for the agent's log.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io/fs"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"time"

	"github.com/kmboyle/fleet/internal/flakelock"
	"github.com/kmboyle/fleet/internal/hub"
	"github.com/kmboyle/fleet/internal/serve"
	"github.com/kmboyle/fleet/internal/tailnet"
)

type hostFlags []hub.Target

func (h *hostFlags) String() string { return "" }

func (h *hostFlags) Set(s string) error {
	t, err := hub.ParseTarget(s)
	if err != nil {
		return err
	}
	*h = append(*h, t)
	return nil
}

func main() {
	log.SetFlags(0)
	log.SetPrefix("fleet-hub: ")
	var targets hostFlags
	flag.Var(&targets, "host", "an agent to poll, as name=url (repeatable)")
	addr := flag.String("addr", "localhost:8088", "listen address")
	lock := flag.String("flake-lock", "", "the configuration's flake.lock: hosts on an older nixpkgs are behind")
	interval := flag.Duration("interval", time.Minute, "how often to poll the agents")
	ui := flag.String("ui", "", "built UI to serve at / (empty: API only)")
	socket := flag.String("tailscale-socket", tailnet.DefaultSocket, "tailscaled's socket, to tell who is calling")
	var operators []string
	flag.Func("operator", "a Tailscale login, machine name or tag that may run actions (repeatable)", func(s string) error {
		operators = append(operators, s)
		return nil
	})
	flag.Parse()
	if len(targets) == 0 {
		log.Fatal("no agents: pass -host name=url")
	}
	seen := map[string]bool{}
	for _, t := range targets {
		if seen[t.Name] {
			log.Fatalf("host %q given twice", t.Name)
		}
		seen[t.Name] = true
	}

	h := hub.New(targets)
	ts := tailnet.New(*socket)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/whoami", ts.WhoAmI(operators))
	mux.HandleFunc("GET /api/fleet", func(w http.ResponseWriter, r *http.Request) {
		reply(w, hub.Summarize(h.Targets, h.Snapshots(), readLock(*lock)))
	})
	for _, t := range targets {
		u, err := url.Parse(t.URL)
		if err != nil {
			log.Fatalf("host %s: %v", t.Name, err)
		}
		prefix := "/api/hosts/" + t.Name
		proxy := &httputil.ReverseProxy{Rewrite: func(r *httputil.ProxyRequest) {
			r.SetURL(u)
			r.Out.Header.Del("X-Fleet-Operator")
			if id := tailnet.Caller(r.In.Context()); id != nil {
				r.Out.Header.Set("X-Fleet-Operator", id.String())
			}
			// The hub checked the browser's origin; to the agent, the
			// request is the hub's own.
			r.Out.Header.Del("Origin")
			r.Out.Header.Del("Sec-Fetch-Site")
		}}
		mux.Handle("GET "+prefix+"/", http.StripPrefix(prefix, proxy))
		mux.Handle("POST "+prefix+"/", ts.Guard(operators, http.StripPrefix(prefix, proxy)))
	}
	if *ui != "" {
		mux.Handle("/", http.FileServer(http.Dir(*ui)))
	}

	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("listening on http://%s, polling %d agents every %s", ln.Addr(), len(targets), *interval)
	go h.Run(context.Background(), *interval)
	if err := serve.Serve(ln, mux); err != nil {
		log.Fatal(err)
	}
	log.Print("stopped")
}

// readLock reads the reference flake.lock on every request, so a pull of
// the configuration shows up without a restart. Nil when there is none.
func readLock(path string) []flakelock.Input {
	if path == "" {
		return nil
	}
	f, err := os.Open(filepath.Clean(path))
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			log.Print(err)
		}
		return nil
	}
	defer f.Close()
	in, err := flakelock.Parse(f)
	if err != nil {
		log.Print(err)
		return nil
	}
	return in
}

func reply(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(v); err != nil {
		log.Print(err)
	}
}

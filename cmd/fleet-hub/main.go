// Command fleet-hub polls Fleet agents and serves one page for the fleet.
//
//	fleet-hub -host name=url [-host name=url ...] [-addr localhost:8088]
//	          [-flake-lock path] [-interval 1m] [-ui dir] [-operator name ...]
//	          [-ntfy-url-file path [-alert-after 3m] [-alert-state path] [-alert-click url]]
//	          [-activity-state path]
//	          [-cve-dir dir [-cve-bin fleet-cve] [-cve-ignore file]]
//
//	GET  /api/activity?limit=50   what operators did through the hub, newest first
//	                              (&host=name: one host's)
//	GET  /api/cve                 CVE counts per host, by severity (with -cve-dir)
//	GET  /api/cve/{name}          one host's CVE findings, worst first
//	GET  /api/fleet               every host: reachable, generation, nixpkgs,
//	                              reboot pending, last upgrade, behind
//	GET  /api/whoami              the caller's tailnet identity, and whether it's an operator
//	GET  /api/hosts/{name}/api/…  proxied to that host's agent
//	POST /api/hosts/{name}/api/…  proxied too, for operators only (-operator: a
//	                              Tailscale login, machine name or tag)
//
// With -ntfy-url-file, the hub also sends alerts to that ntfy topic: a
// host not answering, a failed unit, a watched unit down, once each has
// lasted -alert-after, and again when it clears.
//
// Each operator POST is kept in an activity log (in -activity-state, if
// given, across restarts): who, which host, what, and how it ended; for a
// started unit, the hub asks the agent until the run ends.
//
// With -cve-dir, the hub keeps an index of the NVD CVE feeds there
// (fleet-cve update, daily) and scans each host's running system against
// it whenever the system or the index changes.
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
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/kmboyle/fleet/internal/action"
	"github.com/kmboyle/fleet/internal/activity"
	"github.com/kmboyle/fleet/internal/alert"
	"github.com/kmboyle/fleet/internal/cve"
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
	ntfyFile := flag.String("ntfy-url-file", "", "file holding the ntfy topic URL to send alerts to (https://ntfy.sh/<topic>); empty: no alerts")
	alertAfter := flag.Duration("alert-after", 3*time.Minute, "how long a problem lasts before it's announced")
	alertState := flag.String("alert-state", "", "file to remember announced problems in, across restarts")
	alertClick := flag.String("alert-click", "", "URL to open when an alert is tapped (the hub's page)")
	activityState := flag.String("activity-state", "", "file to keep the activity log in, across restarts")
	cveDir := flag.String("cve-dir", "", "directory for the CVE index; empty: no CVE scans")
	cveBin := flag.String("cve-bin", "fleet-cve", "the fleet-cve program")
	cveIgnore := flag.String("cve-ignore", "", "file of CVE ids and package names not to report, one per line")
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
	acts := &activity.Log{Path: *activityState, Logf: log.Printf}
	if err := acts.Load(); err != nil {
		log.Fatalf("activity: %v", err)
	}
	mux.HandleFunc("GET /api/activity", func(w http.ResponseWriter, r *http.Request) {
		n, err := strconv.Atoi(r.URL.Query().Get("limit"))
		if err != nil || n <= 0 {
			n = 50
		}
		reply(w, acts.Recent(min(n, 500), r.URL.Query().Get("host")))
	})
	mux.HandleFunc("GET /api/fleet", func(w http.ResponseWriter, r *http.Request) {
		reply(w, hub.Summarize(h.Targets, h.Snapshots(), readLock(*lock)))
	})
	var scanner *cve.Scanner
	if *cveDir != "" {
		hosts := map[string]string{}
		for _, t := range targets {
			hosts[t.Name] = t.URL
		}
		scanner = &cve.Scanner{Bin: *cveBin, Dir: *cveDir, Ignore: *cveIgnore, Hosts: hosts, Client: &http.Client{}, Logf: log.Printf}
		mux.HandleFunc("GET /api/cve", func(w http.ResponseWriter, r *http.Request) {
			reply(w, scanner.Summaries())
		})
		mux.HandleFunc("GET /api/cve/{name}", func(w http.ResponseWriter, r *http.Request) {
			res, err := scanner.Result(r.PathValue("name"))
			if errors.Is(err, fs.ErrNotExist) {
				http.NotFound(w, r)
				return
			}
			reply(w, res) // not scanned yet: an empty result, no path
		})
	}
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
		mux.Handle("POST "+prefix+"/", ts.Guard(operators, http.StripPrefix(prefix, acts.Record(t.Name, proxy))))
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
	go acts.Follow(context.Background(), unitState(h), 15*time.Second)
	if scanner != nil {
		go scanner.Run(context.Background(), 10*time.Minute, 24*time.Hour)
	}
	if *ntfyFile != "" {
		b, err := os.ReadFile(*ntfyFile)
		if err != nil {
			log.Fatal(err)
		}
		topic := strings.TrimSpace(string(b))
		if u, err := url.Parse(topic); err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
			log.Fatalf("%s: want a topic URL like https://ntfy.sh/<topic>", *ntfyFile)
		}
		tr := &alert.Tracker{After: *alertAfter, Path: *alertState}
		if err := tr.Load(); err != nil {
			log.Fatalf("alert state: %v", err)
		}
		n := alert.Ntfy{URL: topic, Click: *alertClick, Client: &http.Client{Timeout: 20 * time.Second}}
		// A host is unreachable once it has missed about two polls.
		stale := 2**interval + 30*time.Second
		log.Printf("alerts on, after %s", *alertAfter) // never log the topic: it's the secret
		go alert.Watch(context.Background(), h, tr, n, 30*time.Second, stale, log.Printf)
	}
	if err := serve.Serve(ln, mux); err != nil {
		log.Fatal(err)
	}
	log.Print("stopped")
}

// unitState asks a host's agent how a unit it started is doing.
func unitState(h *hub.Hub) activity.UnitState {
	urls := map[string]string{}
	for _, t := range h.Targets {
		urls[t.Name] = t.URL
	}
	return func(ctx context.Context, host, unit string) (action.State, error) {
		var s action.State
		base, ok := urls[host]
		if !ok {
			return s, activity.ErrUnknownUnit
		}
		ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/api/unit?unit="+url.QueryEscape(unit), nil)
		if err != nil {
			return s, err
		}
		resp, err := h.Client.Do(req)
		if err != nil {
			return s, err
		}
		defer resp.Body.Close()
		switch resp.StatusCode {
		case http.StatusOK:
			return s, json.NewDecoder(resp.Body).Decode(&s)
		case http.StatusNotFound:
			return s, activity.ErrUnknownUnit
		default:
			return s, fmt.Errorf("%s /api/unit: %s", host, resp.Status)
		}
	}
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

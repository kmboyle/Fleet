// Package cve keeps a CVE scan of each host's running system, using the
// fleet-cve program (Rust, ../../cve): `fleet-cve update` refreshes a local
// index of the NVD feeds, `fleet-cve scan` matches a package list against
// it.
//
// A host is rescanned when its running system or the index changes; the
// agent's /api/packages gives the system's store path and package list.
package cve

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// Finding is one CVE affecting one package, as fleet-cve prints it.
type Finding struct {
	Pname     string   `json:"pname"`
	Version   string   `json:"version"`
	ID        string   `json:"id"`
	Score     *float64 `json:"score,omitempty"`
	Severity  string   `json:"severity,omitempty"`
	Published string   `json:"published"`
	Summary   string   `json:"summary"`
	// The oldest release the advisory says is fixed ("": none named yet).
	Fixed string `json:"fixed,omitempty"`
}

// Result is a host's latest scan.
type Result struct {
	Host string `json:"host"`
	// The system scanned, and when.
	Path    string    `json:"path,omitempty"`
	Scanned time.Time `json:"scanned,omitzero"`
	// When the index the scan used was refreshed from the NVD.
	Updated  time.Time `json:"updated,omitzero"`
	Packages int       `json:"packages"`
	Findings []Finding `json:"findings"`
	// The last attempt's error; an earlier good scan stays.
	Error string `json:"error,omitempty"`
}

// Summary is a Result without the findings. It counts CVEs, not
// findings: one CVE in three installed ffmpeg versions is one.
type Summary struct {
	Host    string    `json:"host"`
	Path    string    `json:"path,omitempty"`
	Scanned time.Time `json:"scanned,omitzero"`
	Updated time.Time `json:"updated,omitzero"`
	Total   int       `json:"total"`
	// By severity ("" for unscored).
	Severity map[string]int `json:"severity"`
	// Critical or high, with a fixed release named for every affected
	// version: the ones an upgrade can clear.
	Fixable int    `json:"fixable"`
	Error   string `json:"error,omitempty"`
}

// Summarize counts r's CVEs by severity, and the fixable ones.
func (r Result) Summarize() Summary {
	s := Summary{Host: r.Host, Path: r.Path, Scanned: r.Scanned, Updated: r.Updated, Severity: map[string]int{}, Error: r.Error}
	type cve struct {
		severity string
		fixed    bool
	}
	seen := map[string]*cve{}
	var ids []string
	for _, f := range r.Findings {
		c, ok := seen[f.ID]
		if !ok {
			c = &cve{severity: f.Severity, fixed: true}
			seen[f.ID] = c
			ids = append(ids, f.ID)
		}
		c.fixed = c.fixed && f.Fixed != ""
	}
	s.Total = len(ids)
	for _, id := range ids {
		c := seen[id]
		s.Severity[c.severity]++
		if c.fixed && (c.severity == "critical" || c.severity == "high") {
			s.Fixable++
		}
	}
	return s
}

// Package is one entry of the agent's /api/packages.
type Package struct {
	Pname   string `json:"pname"`
	Version string `json:"version"`
}

// Packages is the agent's /api/packages reply.
type Packages struct {
	Path     string    `json:"path"`
	Packages []Package `json:"packages"`
}

// Scanner runs fleet-cve for a set of hosts.
type Scanner struct {
	Bin    string // fleet-cve
	Dir    string // the index lives here
	Ignore string // CVE ids and package names not to report, one per line ("": none)
	// Hosts maps a host name to its agent's URL.
	Hosts  map[string]string
	Client *http.Client
	Logf   func(string, ...any)

	mu      sync.Mutex
	results map[string]Result
}

func (s *Scanner) index() string { return filepath.Join(s.Dir, "index.json.gz") }

// indexTime is when the index was last written; zero if there is none.
func (s *Scanner) indexTime() time.Time {
	fi, err := os.Stat(s.index())
	if err != nil {
		return time.Time{}
	}
	return fi.ModTime()
}

// binFile remembers which fleet-cve last updated the index.
func (s *Scanner) binFile() string { return filepath.Join(s.Dir, "fleet-cve.path") }

// bin is fleet-cve's resolved path: a new build has a new store path.
func (s *Scanner) bin() string {
	p, err := exec.LookPath(s.Bin)
	if err != nil {
		return s.Bin
	}
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return p
}

// Run updates the index when it's older than updateEvery (or missing),
// or was last updated by another fleet-cve (which may read the feeds
// differently, and rebuilds the index then), and checks every host for
// changes every checkEvery, until ctx ends.
func (s *Scanner) Run(ctx context.Context, checkEvery, updateEvery time.Duration) {
	last, _ := os.ReadFile(s.binFile())
	newBin := string(last) != s.bin()
	for {
		if t := s.indexTime(); newBin || time.Since(t) >= updateEvery {
			if err := s.Update(ctx); err != nil {
				s.Logf("cve update: %v", err)
			} else if newBin {
				if err := os.WriteFile(s.binFile(), []byte(s.bin()), 0o644); err != nil {
					s.Logf("cve: %v", err)
				}
			}
			newBin = false
		}
		s.ScanAll(ctx)
		select {
		case <-ctx.Done():
			return
		case <-time.After(checkEvery):
		}
	}
}

// Update runs `fleet-cve update`. The first one downloads every yearly
// feed (~300 MB); later ones the last eight days' changes.
func (s *Scanner) Update(ctx context.Context) error {
	start := time.Now()
	cmd := exec.CommandContext(ctx, s.Bin, "update", "--dir", s.Dir)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%w: %s", err, lastLine(stderr.Bytes()))
	}
	s.Logf("cve index updated in %s: %s", time.Since(start).Round(time.Second), lastLine(stderr.Bytes()))
	return nil
}

// ScanAll rescans each host whose system or index changed.
func (s *Scanner) ScanAll(ctx context.Context) {
	if s.indexTime().IsZero() {
		return
	}
	for name, url := range s.Hosts {
		if err := s.scanHost(ctx, name, url); err != nil {
			s.Logf("cve scan %s: %v", name, err)
			s.mu.Lock()
			r := s.results[name]
			r.Host, r.Error = name, err.Error()
			s.set(r)
			s.mu.Unlock()
		}
	}
}

func (s *Scanner) scanHost(ctx context.Context, name, url string) error {
	// A Pi's first closure walk takes a while.
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	var pkgs Packages
	if err := s.get(ctx, url+"/api/packages", &pkgs); err != nil {
		return err
	}
	updated := s.indexTime()
	s.mu.Lock()
	prev, ok := s.results[name]
	s.mu.Unlock()
	if ok && prev.Error == "" && prev.Path == pkgs.Path && prev.Updated.Equal(updated) {
		return nil
	}
	findings, err := s.scan(ctx, pkgs.Packages)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.set(Result{Host: name, Path: pkgs.Path, Scanned: time.Now(), Updated: updated, Packages: len(pkgs.Packages), Findings: findings})
	return nil
}

// set stores r; s.mu must be held.
func (s *Scanner) set(r Result) {
	if s.results == nil {
		s.results = map[string]Result{}
	}
	s.results[r.Host] = r
}

func (s *Scanner) scan(ctx context.Context, pkgs []Package) ([]Finding, error) {
	args := []string{"scan", "--dir", s.Dir}
	if s.Ignore != "" {
		args = append(args, "--ignore", s.Ignore)
	}
	in, err := json.Marshal(pkgs)
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, s.Bin, args...)
	cmd.Stdin = bytes.NewReader(in)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("%w: %s", err, lastLine(stderr.Bytes()))
	}
	var out struct {
		Findings []Finding `json:"findings"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &out); err != nil {
		return nil, err
	}
	if out.Findings == nil {
		out.Findings = []Finding{}
	}
	return out.Findings, nil
}

func (s *Scanner) get(ctx context.Context, url string, v any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := s.Client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: %s", url, resp.Status)
	}
	return json.NewDecoder(resp.Body).Decode(v)
}

// ErrNoScan is Result's answer for a host not scanned yet.
var ErrNoScan = errors.New("not scanned yet")

// Result is a host's latest scan.
func (s *Scanner) Result(host string) (Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.results[host]
	if !ok {
		if _, known := s.Hosts[host]; !known {
			return r, fs.ErrNotExist
		}
		return Result{Host: host, Findings: []Finding{}}, ErrNoScan
	}
	return r, nil
}

// Summaries lists every host's counts, hosts not scanned yet included.
func (s *Scanner) Summaries() []Summary {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []Summary{}
	for name := range s.Hosts {
		r, ok := s.results[name]
		if !ok {
			r = Result{Host: name}
		}
		out = append(out, r.Summarize())
	}
	slices.SortFunc(out, func(a, b Summary) int { return strings.Compare(a.Host, b.Host) })
	return out
}

func lastLine(b []byte) string {
	b = bytes.TrimSpace(b)
	if i := bytes.LastIndexByte(b, '\n'); i >= 0 {
		b = b[i+1:]
	}
	return string(b)
}

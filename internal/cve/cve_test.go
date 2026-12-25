package cve

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// fakeBin is a fleet-cve stand-in: update writes the index, scan reports
// one finding per package named "curl" and records its stdin.
const fakeBin = `#!/bin/sh
dir=$3
case $1 in
update) echo x > "$dir/index.json.gz"; echo u >> "$dir/updates"; echo "42 advisories" >&2 ;;
scan)
  cat > "$dir/stdin.json"
  if grep -q '"curl"' "$dir/stdin.json"; then
    echo '{"updated":1,"findings":[{"pname":"curl","version":"8.10.0","id":"CVE-2026-10","score":7.5,"severity":"high","published":"2026-02-01","summary":"bug"}]}'
  else
    echo '{"updated":1,"findings":[]}'
  fi
  [ "$4" = --ignore ] && cp "$5" "$dir/ignore-seen"
  ;;
esac
`

func TestScanner(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "fleet-cve")
	if err := os.WriteFile(bin, []byte(fakeBin), 0o755); err != nil {
		t.Fatal(err)
	}
	path := "/nix/store/aaa-nixos-system-a"
	calls := 0
	agent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		json.NewEncoder(w).Encode(Packages{Path: path, Packages: []Package{{"curl", "8.10.0"}, {"bash", "5.3"}}})
	}))
	defer agent.Close()
	down := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "nope", http.StatusBadGateway)
	}))
	defer down.Close()

	ignore := filepath.Join(dir, "ignore")
	os.WriteFile(ignore, []byte("CVE-2026-9\n"), 0o644)
	s := &Scanner{
		Bin: bin, Dir: dir, Ignore: ignore,
		Hosts:  map[string]string{"desk": agent.URL, "pi": down.URL, "new": "http://127.0.0.1:1"},
		Client: http.DefaultClient,
		Logf:   t.Logf,
	}

	// No index yet: nothing scanned, and nothing asked.
	s.ScanAll(context.Background())
	if calls != 0 {
		t.Fatalf("asked the agent %d times without an index", calls)
	}
	if _, err := s.Result("desk"); err != ErrNoScan {
		t.Fatalf("Result before a scan: %v", err)
	}
	if _, err := s.Result("other"); err == nil {
		t.Fatal("Result for an unknown host")
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { s.Run(ctx, time.Hour, 24*time.Hour); close(done) }()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if r, err := s.Result("desk"); err == nil && r.Path != "" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no scan")
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	<-done

	r, _ := s.Result("desk")
	if r.Path != path || r.Packages != 2 || len(r.Findings) != 1 || r.Findings[0].ID != "CVE-2026-10" || *r.Findings[0].Score != 7.5 {
		t.Errorf("desk result = %+v", r)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "ignore-seen")); string(b) != "CVE-2026-9\n" {
		t.Errorf("ignore file not passed: %q", b)
	}
	sum := s.Summaries()
	if len(sum) != 3 || sum[0].Host != "desk" || sum[0].Total != 1 || sum[0].Severity["high"] != 1 {
		t.Errorf("summaries = %+v", sum)
	}
	if sum[2].Host != "pi" || sum[2].Error == "" {
		t.Errorf("pi should carry its error: %+v", sum[2])
	}

	// Same system, same index: the agent is asked, fleet-cve isn't run.
	os.Remove(filepath.Join(dir, "stdin.json"))
	s.ScanAll(context.Background())
	if _, err := os.Stat(filepath.Join(dir, "stdin.json")); err == nil {
		t.Error("rescanned an unchanged system")
	}
	// A new system is scanned again.
	path = "/nix/store/bbb-nixos-system-b"
	s.ScanAll(context.Background())
	if r, _ := s.Result("desk"); r.Path != path {
		t.Errorf("after a switch: %+v", r)
	}
}

// A fleet-cve other than the one that last updated the index (a deploy
// with new feed rules) updates it right away, not a day later.
func TestUpdatesForNewBin(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "fleet-cve")
	if err := os.WriteFile(bin, []byte(fakeBin), 0o755); err != nil {
		t.Fatal(err)
	}
	scans := make(chan struct{}, 10)
	agent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(Packages{Path: "/nix/store/aaa", Packages: []Package{{"bash", "5.3"}}})
		scans <- struct{}{}
	}))
	defer agent.Close()
	s := &Scanner{Bin: bin, Dir: dir, Hosts: map[string]string{"desk": agent.URL}, Client: http.DefaultClient, Logf: t.Logf}

	// One pass of Run: it updates if it's going to, then scans.
	pass := func() {
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() { s.Run(ctx, time.Hour, 24*time.Hour); close(done) }()
		select {
		case <-scans:
		case <-time.After(5 * time.Second):
			t.Fatal("no scan")
		}
		cancel()
		<-done
	}
	updates := func() int {
		b, _ := os.ReadFile(filepath.Join(dir, "updates"))
		return len(b) / 2
	}

	pass() // no index
	pass() // fresh index, same fleet-cve
	if n := updates(); n != 1 {
		t.Fatalf("%d updates, want 1", n)
	}
	other := filepath.Join(dir, "fleet-cve-2")
	if err := os.WriteFile(other, []byte(fakeBin), 0o755); err != nil {
		t.Fatal(err)
	}
	s.Bin = other
	pass()
	if n := updates(); n != 2 {
		t.Fatalf("%d updates after a new fleet-cve, want 2", n)
	}
}

func TestSummarizeCountsCves(t *testing.T) {
	r := Result{Findings: []Finding{
		// one CVE in two ffmpeg versions, fixed for both
		{Pname: "ffmpeg", Version: "8.1.3", ID: "CVE-1", Severity: "high", Fixed: "9.1"},
		{Pname: "ffmpeg", Version: "9.0.2", ID: "CVE-1", Severity: "high", Fixed: "9.1"},
		// fixed for one version but not the other: not fixable
		{Pname: "ffmpeg", Version: "8.1.3", ID: "CVE-2", Severity: "critical", Fixed: "8.1.4"},
		{Pname: "ffmpeg", Version: "9.0.2", ID: "CVE-2", Severity: "critical"},
		{Pname: "linux", Version: "6.18.68", ID: "CVE-3", Fixed: "6.18.69"},
		{Pname: "curl", Version: "8.10.0", ID: "CVE-4", Severity: "medium", Fixed: "8.11.1"},
	}}
	s := r.Summarize()
	if s.Total != 4 || s.Fixable != 1 || s.Severity["high"] != 1 || s.Severity["critical"] != 1 || s.Severity[""] != 1 || s.Severity["medium"] != 1 {
		t.Errorf("summary = %+v", s)
	}
}

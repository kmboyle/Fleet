package alert

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kmboyle/fleet/internal/health"
	"github.com/kmboyle/fleet/internal/hub"
	"github.com/kmboyle/fleet/internal/nixos"
)

var t0 = time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)

func TestProblems(t *testing.T) {
	s := hub.Snapshot{
		Host:     &nixos.Host{},
		LastSeen: t0,
		Health: &health.Health{
			Failed: []health.Unit{
				{Unit: "blocky.service", LoadState: "loaded", ActiveState: "failed", Result: "exit-code"},
				{Unit: "nixos-upgrade.service", LoadState: "loaded", ActiveState: "failed", Result: "exit-code"},
			},
			Watched: []health.Unit{
				{Unit: "blocky.service", LoadState: "loaded", ActiveState: "failed", Result: "exit-code"},
				{Unit: "dnscrypt-proxy.service", LoadState: "loaded", ActiveState: "active", SubState: "running"},
				{Unit: "typo.service", LoadState: "not-found", ActiveState: "inactive"},
				{Unit: "jellyfin.service", LoadState: "loaded", ActiveState: "activating", SubState: "auto-restart"},
			},
		},
	}
	ps, known := Problems(s, t0.Add(time.Minute), 3*time.Minute)
	want := []Problem{
		{"unit:blocky.service", "blocky.service failed (exit-code)"},
		{"unit:nixos-upgrade.service", "nixos-upgrade.service failed (exit-code)"},
		{"unit:typo.service", "typo.service is missing"},
		{"unit:jellyfin.service", "jellyfin.service is activating (auto-restart)"},
	}
	if !known || !reflect.DeepEqual(ps, want) {
		t.Errorf("got %v %v\nwant %v", known, ps, want)
	}

	s.Err = "connection refused"
	ps, known = Problems(s, t0.Add(4*time.Minute), 3*time.Minute)
	if known || len(ps) != 1 || ps[0].Key != Unreachable || !strings.HasSuffix(ps[0].Text, "(connection refused)") {
		t.Errorf("stale: %v %v", known, ps)
	}

	ps, known = Problems(hub.Snapshot{}, t0, 3*time.Minute)
	if known || len(ps) != 1 || ps[0].Text != "not answering" {
		t.Errorf("never seen: %v %v", known, ps)
	}
}

func TestTracker(t *testing.T) {
	path := filepath.Join(t.TempDir(), "alerts.json")
	tr := &Tracker{After: 3 * time.Minute, Path: path}
	if err := tr.Load(); err != nil {
		t.Fatal(err)
	}
	blocky := Problem{"unit:blocky.service", "blocky.service failed (exit-code)"}
	at := func(m int) time.Time { return t0.Add(time.Duration(m) * time.Minute) }

	// A blip (a restart during a switch) is never announced.
	if evs := tr.Observe("fortress", []Problem{blocky}, true, at(0)); len(evs) != 0 {
		t.Fatalf("new problem: %v", evs)
	}
	if evs := tr.Observe("fortress", nil, true, at(1)); len(evs) != 0 {
		t.Fatalf("blip cleared: %v", evs)
	}

	// One that lasts is, once.
	tr.Observe("fortress", []Problem{blocky}, true, at(2))
	if evs := tr.Observe("fortress", []Problem{blocky}, true, at(4)); len(evs) != 0 {
		t.Fatalf("too soon: %v", evs)
	}
	evs := tr.Observe("fortress", []Problem{blocky}, true, at(5))
	if len(evs) != 1 || evs[0].Resolved || evs[0].Text != blocky.Text {
		t.Fatalf("lasting: %v", evs)
	}
	// Not sent (ntfy down): offered again.
	if evs := tr.Observe("fortress", []Problem{blocky}, true, at(6)); len(evs) != 1 {
		t.Fatalf("unsent: %v", evs)
	}
	if err := tr.Sent(evs); err != nil {
		t.Fatal(err)
	}
	if evs := tr.Observe("fortress", []Problem{blocky}, true, at(7)); len(evs) != 0 {
		t.Fatalf("sent: %v", evs)
	}

	// A restarted hub remembers it; the host isn't answering yet, so the
	// unit stays as it was.
	tr = &Tracker{After: 3 * time.Minute, Path: path}
	if err := tr.Load(); err != nil {
		t.Fatal(err)
	}
	down := Problem{Unreachable, "not answering"}
	if evs := tr.Observe("fortress", []Problem{down}, false, at(8)); len(evs) != 0 {
		t.Fatalf("after restart: %v", evs)
	}
	evs = tr.Observe("fortress", []Problem{down}, false, at(11))
	if len(evs) != 1 || evs[0].Key != Unreachable {
		t.Fatalf("down: %v", evs)
	}
	tr.Sent(evs)

	// Back, and blocky recovered: both clear.
	evs = tr.Observe("fortress", nil, true, at(12))
	if len(evs) != 2 || !evs[0].Resolved || !evs[1].Resolved {
		t.Fatalf("recovered: %v", evs)
	}
	tr.Sent(evs)
	if evs := tr.Observe("fortress", nil, true, at(13)); len(evs) != 0 {
		t.Fatalf("after recovery: %v", evs)
	}
}

func TestNtfy(t *testing.T) {
	var got *http.Request
	var body string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r
		b, _ := io.ReadAll(r.Body)
		body = string(b)
		io.WriteString(w, `{"id":"x"}`)
	}))
	defer srv.Close()

	n := Ntfy{URL: srv.URL + "/fleet-topic", Click: "http://hub:8088"}
	err := n.Notify(context.Background(), "fortress", []Event{
		{Host: "fortress", Key: Unreachable, Resolved: true, Text: "not answering"},
		{Host: "fortress", Key: "unit:blocky.service", Text: "blocky.service failed (exit-code)"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.Method != http.MethodPost || got.URL.Path != "/fleet-topic" {
		t.Errorf("request: %s %s", got.Method, got.URL)
	}
	h := got.Header
	if h.Get("Title") != "fortress: 1 problem" || h.Get("Priority") != "high" || h.Get("Tags") != "warning" || h.Get("Click") != "http://hub:8088" {
		t.Errorf("headers: %v", h)
	}
	if want := "✗ blocky.service failed (exit-code)\n✓ answering again"; body != want {
		t.Errorf("body %q, want %q", body, want)
	}

	srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"error":"limit reached"}`, http.StatusTooManyRequests)
	})
	err = n.Notify(context.Background(), "fortress", []Event{{Key: Unreachable, Resolved: true}})
	if err == nil || !strings.Contains(err.Error(), "429") {
		t.Errorf("error: %v", err)
	}
}

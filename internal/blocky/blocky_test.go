package blocky

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// fake is blocky's blocking API, as 0.38.0 serves it.
func fake(t *testing.T) (*httptest.Server, *Status) {
	t.Helper()
	st := &Status{Enabled: true}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/blocking/status", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if st.Enabled {
			w.Write([]byte(`{"enabled":true}`))
			return
		}
		w.Write([]byte(`{"enabled":false,"autoEnableInSec":299,"disabledGroups":["ads","adult","custom"]}`))
	})
	mux.HandleFunc("GET /api/blocking/disable", func(w http.ResponseWriter, r *http.Request) {
		if _, err := time.ParseDuration(r.URL.Query().Get("duration")); err != nil {
			http.Error(w, "bad duration", http.StatusBadRequest)
			return
		}
		st.Enabled = false
	})
	mux.HandleFunc("GET /api/blocking/enable", func(w http.ResponseWriter, r *http.Request) {
		st.Enabled = true
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv, st
}

func TestPauseResume(t *testing.T) {
	srv, _ := fake(t)
	c := New(srv.URL + "/")
	ctx := context.Background()

	s, err := c.Status(ctx)
	if err != nil || !s.Enabled {
		t.Fatalf("Status = %+v, %v; want enabled", s, err)
	}
	if err := c.Pause(ctx, 5*time.Minute); err != nil {
		t.Fatal(err)
	}
	s, err = c.Status(ctx)
	if err != nil || s.Enabled || s.AutoEnableInSec != 299 || len(s.DisabledGroups) != 3 {
		t.Fatalf("after Pause: %+v, %v", s, err)
	}
	if err := c.Resume(ctx); err != nil {
		t.Fatal(err)
	}
	if s, _ = c.Status(ctx); !s.Enabled {
		t.Fatalf("after Resume: %+v", s)
	}
}

func TestPauseBounds(t *testing.T) {
	srv, st := fake(t)
	c := New(srv.URL)
	for _, d := range []time.Duration{0, 30 * time.Second, 2 * time.Hour} {
		if err := c.Pause(context.Background(), d); err == nil {
			t.Errorf("Pause(%v): no error", d)
		}
	}
	if !st.Enabled {
		t.Error("an out-of-bounds pause reached blocky")
	}
}

func TestError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "unknown group", http.StatusBadRequest)
	}))
	defer srv.Close()
	if err := New(srv.URL).Resume(context.Background()); err == nil || err.Error() != "blocky: /api/blocking/enable: unknown group" {
		t.Errorf("err = %v", err)
	}
}

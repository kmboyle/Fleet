package tailnet

import (
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

// fakeTailscaled answers whois for two peers, shaped like tailscaled's
// LocalAPI, and 404 for anything else.
func fakeTailscaled(t *testing.T) *Client {
	peers := map[string]string{
		"100.64.0.1": `{"Node": {"ComputedName": "desktop"}, "UserProfile": {"LoginName": "me@example.com"}}`,
		"100.64.0.2": `{"Node": {"ComputedName": "ci", "Tags": ["tag:ci"]}, "UserProfile": {"LoginName": "tagged-devices"}}`,
	}
	sock := filepath.Join(t.TempDir(), "tailscaled.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ip, _, _ := net.SplitHostPort(r.URL.Query().Get("addr"))
		body, ok := peers[ip]
		if r.URL.Path != "/localapi/v0/whois" || !ok {
			http.NotFound(w, r)
			return
		}
		w.Write([]byte(body))
	}))
	srv.Listener = ln
	srv.Start()
	t.Cleanup(srv.Close)
	return New(sock)
}

func TestWhoIs(t *testing.T) {
	c := fakeTailscaled(t)
	id, err := c.WhoIs(t.Context(), "100.64.0.1:51234")
	if err != nil || id.Node != "desktop" || id.Login != "me@example.com" {
		t.Fatalf("desktop: %+v, %v", id, err)
	}
	id, err = c.WhoIs(t.Context(), "100.64.0.2:51234")
	if err != nil || id.Login != "" || !id.Matches([]string{"tag:ci"}) || id.Matches([]string{"tagged-devices"}) {
		t.Fatalf("tagged node: %+v, %v", id, err)
	}
	if _, err := c.WhoIs(t.Context(), "127.0.0.1:51234"); err != ErrNotPeer {
		t.Fatalf("localhost: %v, want ErrNotPeer", err)
	}
}

func TestGuard(t *testing.T) {
	c := fakeTailscaled(t)
	ok := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(Caller(r.Context()).Node))
	})
	for _, tt := range []struct {
		name      string
		operators []string
		from      string
		header    [2]string
		want      int
	}{
		{"by login", []string{"me@example.com"}, "100.64.0.1:1", [2]string{}, http.StatusOK},
		{"by machine", []string{"desktop"}, "100.64.0.1:1", [2]string{}, http.StatusOK},
		{"by tag", []string{"tag:ci"}, "100.64.0.2:1", [2]string{}, http.StatusOK},
		{"not an operator", []string{"me@example.com"}, "100.64.0.2:1", [2]string{}, http.StatusForbidden},
		{"off the tailnet", []string{"me@example.com"}, "127.0.0.1:1", [2]string{}, http.StatusForbidden},
		{"no operators", nil, "100.64.0.1:1", [2]string{}, http.StatusForbidden},
		{"same origin", []string{"desktop"}, "100.64.0.1:1", [2]string{"Sec-Fetch-Site", "same-origin"}, http.StatusOK},
		{"cross-site", []string{"desktop"}, "100.64.0.1:1", [2]string{"Sec-Fetch-Site", "cross-site"}, http.StatusForbidden},
		{"foreign origin", []string{"desktop"}, "100.64.0.1:1", [2]string{"Origin", "https://evil.example"}, http.StatusForbidden},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodPost, "http://fleet:8087/api/actions/upgrade", nil)
			r.RemoteAddr = tt.from
			if tt.header[0] != "" {
				r.Header.Set(tt.header[0], tt.header[1])
			}
			w := httptest.NewRecorder()
			c.Guard(tt.operators, ok).ServeHTTP(w, r)
			if w.Code != tt.want {
				t.Fatalf("status %d, want %d: %s", w.Code, tt.want, strings.TrimSpace(w.Body.String()))
			}
		})
	}
}

// Package tailnet asks the local tailscaled who is on the other end of a
// connection, so that actions can be limited to listed people and machines.
//
// tailscaled's LocalAPI answers whois to any local user, so the agent and
// the hub need no privileges for it.
package tailnet

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"slices"
	"time"
)

const DefaultSocket = "/var/run/tailscale/tailscaled.sock"

// ErrNotPeer is returned for an address that isn't on the tailnet:
// localhost, or the LAN.
var ErrNotPeer = errors.New("not a tailnet peer")

// Identity is who a tailnet address belongs to.
type Identity struct {
	Node  string   `json:"node"`            // machine name: kbznixhypr
	Login string   `json:"login,omitempty"` // its owner; empty for a tagged node
	Tags  []string `json:"tags,omitempty"`  // tag:server, ...
}

func (id *Identity) String() string {
	switch {
	case id.Login != "":
		return id.Node + " (" + id.Login + ")"
	case len(id.Tags) > 0:
		return fmt.Sprintf("%s %v", id.Node, id.Tags)
	}
	return id.Node
}

// Matches reports whether id is one of operators: a login name, a machine
// name, or a tag.
func (id *Identity) Matches(operators []string) bool {
	for _, op := range operators {
		if op == id.Node || (id.Login != "" && op == id.Login) || slices.Contains(id.Tags, op) {
			return true
		}
	}
	return false
}

type Client struct {
	http *http.Client
}

func New(socket string) *Client {
	return &Client{http: &http.Client{
		Timeout: 5 * time.Second,
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				var d net.Dialer
				return d.DialContext(ctx, "unix", socket)
			},
		},
	}}
}

// WhoIs looks up a request's RemoteAddr (ip:port).
func (c *Client) WhoIs(ctx context.Context, remoteAddr string) (*Identity, error) {
	u := "http://local-tailscaled.sock/localapi/v0/whois?addr=" + url.QueryEscape(remoteAddr)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("tailscale whois: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, ErrNotPeer
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("tailscale whois: %s", resp.Status)
	}
	var w struct {
		Node struct {
			ComputedName string
			Tags         []string
		}
		UserProfile struct {
			LoginName string
		}
	}
	if err := json.NewDecoder(resp.Body).Decode(&w); err != nil {
		return nil, fmt.Errorf("tailscale whois: %w", err)
	}
	id := &Identity{Node: w.Node.ComputedName, Tags: w.Node.Tags}
	// A tagged node's profile is the shared "tagged-devices", not a person.
	if len(id.Tags) == 0 {
		id.Login = w.UserProfile.LoginName
	}
	return id, nil
}

type ctxKey struct{}

// Caller is the operator Guard let through.
func Caller(ctx context.Context) *Identity {
	id, _ := ctx.Value(ctxKey{}).(*Identity)
	return id
}

// Guard lets a request through only from one of operators. It also
// refuses cross-origin browser requests: otherwise any page an operator
// visits could post to Fleet from the operator's own tailnet address.
// With no operators, it refuses everything.
func (c *Client) Guard(operators []string, next http.Handler) http.Handler {
	return http.NewCrossOriginProtection().Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if len(operators) == 0 {
			http.Error(w, "actions are off: no operators configured", http.StatusForbidden)
			return
		}
		id, err := c.WhoIs(r.Context(), r.RemoteAddr)
		if errors.Is(err, ErrNotPeer) {
			http.Error(w, "only tailnet peers may run actions", http.StatusForbidden)
			return
		}
		if err != nil {
			log.Print(err)
			http.Error(w, "can't tell who you are", http.StatusBadGateway)
			return
		}
		if !id.Matches(operators) {
			log.Printf("refused %s %s from %s", r.Method, r.URL.Path, id)
			http.Error(w, id.String()+" is not an operator", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxKey{}, id)))
	}))
}

// WhoAmI answers GET /api/whoami: who the caller is and whether they may
// run actions, for the UI to show or hide them. Off the tailnet, identity
// is null.
func (c *Client) WhoAmI(operators []string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := c.WhoIs(r.Context(), r.RemoteAddr)
		if err != nil && !errors.Is(err, ErrNotPeer) {
			log.Print(err)
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(struct {
			Identity *Identity `json:"identity"`
			Operator bool      `json:"operator"`
		}{id, id != nil && id.Matches(operators)})
	}
}

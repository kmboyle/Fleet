// Package blocky talks to blocky's HTTP API (ports.http): whether DNS
// blocking is on, and pausing it for a while.
//
// The endpoints are blocky's docs/api/openapi.yaml (checked against
// 0.38.0): GET /api/blocking/status, /api/blocking/enable and
// /api/blocking/disable?duration=.
package blocky

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Status is blocky's api.BlockingStatus.
type Status struct {
	Enabled bool `json:"enabled"`
	// AutoEnableInSec is how long until a pause ends; 0 if blocking is on,
	// or off with no end.
	AutoEnableInSec int      `json:"autoEnableInSec,omitempty"`
	DisabledGroups  []string `json:"disabledGroups,omitempty"`
}

// The shortest and longest pause Fleet asks for. Blocky would also take
// no duration at all, meaning until someone turns blocking back on; Fleet
// never asks for that, so a forgotten pause always ends.
const (
	MinPause = time.Minute
	MaxPause = time.Hour
)

type Client struct {
	base string // e.g. http://127.0.0.1:4000
	http *http.Client
}

func New(base string) *Client {
	return &Client{base: strings.TrimSuffix(base, "/"), http: &http.Client{Timeout: 5 * time.Second}}
}

func (c *Client) Status(ctx context.Context) (Status, error) {
	var s Status
	body, err := c.get(ctx, "/api/blocking/status", nil)
	if err != nil {
		return s, err
	}
	if err := json.Unmarshal(body, &s); err != nil {
		return s, fmt.Errorf("blocky status: %w", err)
	}
	return s, nil
}

// Pause turns blocking off for d, which must be within MinPause and
// MaxPause; blocky turns it back on by itself.
func (c *Client) Pause(ctx context.Context, d time.Duration) error {
	if d < MinPause || d > MaxPause {
		return fmt.Errorf("pause must be between %v and %v", MinPause, MaxPause)
	}
	_, err := c.get(ctx, "/api/blocking/disable", url.Values{"duration": {fmt.Sprintf("%ds", int(d.Seconds()))}})
	return err
}

// Resume turns blocking back on now.
func (c *Client) Resume(ctx context.Context) error {
	_, err := c.get(ctx, "/api/blocking/enable", nil)
	return err
}

func (c *Client) get(ctx context.Context, path string, q url.Values) ([]byte, error) {
	u := c.base + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("blocky: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	if err != nil {
		return nil, fmt.Errorf("blocky: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		msg := strings.TrimSpace(string(body))
		if msg == "" {
			msg = resp.Status
		}
		return nil, errors.New("blocky: " + path + ": " + msg)
	}
	return body, nil
}

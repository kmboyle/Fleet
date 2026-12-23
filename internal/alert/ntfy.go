package alert

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/kmboyle/fleet/internal/hub"
)

// Ntfy publishes to an ntfy topic (https://docs.ntfy.sh/publish/).
type Ntfy struct {
	URL    string // the topic: https://ntfy.sh/<topic>
	Click  string // opened when the notification is tapped; may be empty
	Client *http.Client
}

// Notify sends one host's events as one message: problems first.
func (n Ntfy) Notify(ctx context.Context, host string, evs []Event) error {
	var lines []string
	problems := 0
	for _, ev := range evs {
		if !ev.Resolved {
			problems++
			lines = append(lines, "✗ "+ev.Text)
		}
	}
	for _, ev := range evs {
		if ev.Resolved {
			lines = append(lines, "✓ "+cleared(ev))
		}
	}
	title, prio, tags := host+": back to normal", "default", "white_check_mark"
	switch {
	case problems == 1:
		title, prio, tags = host+": 1 problem", "high", "warning"
	case problems > 1:
		title, prio, tags = fmt.Sprintf("%s: %d problems", host, problems), "high", "warning"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, n.URL, strings.NewReader(strings.Join(lines, "\n")))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "text/plain; charset=utf-8")
	req.Header.Set("Title", title)
	req.Header.Set("Priority", prio)
	req.Header.Set("Tags", tags)
	if n.Click != "" {
		req.Header.Set("Click", n.Click)
	}
	c := n.Client
	if c == nil {
		c = http.DefaultClient
	}
	resp, err := c.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("ntfy: %s: %s", resp.Status, strings.TrimSpace(string(b)))
	}
	return nil
}

func cleared(ev Event) string {
	if ev.Key == Unreachable {
		return "answering again"
	}
	return strings.TrimPrefix(ev.Key, "unit:") + " is OK again"
}

// Watch checks the hub's snapshots every interval, until ctx ends, and
// sends what Tracker says to announce. stale: see Problems.
func Watch(ctx context.Context, h *hub.Hub, t *Tracker, n Ntfy, every, stale time.Duration, logf func(string, ...any)) {
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		now := time.Now()
		snaps := h.Snapshots()
		for _, target := range h.Targets {
			ps, known := Problems(snaps[target.Name], now, stale)
			evs := t.Observe(target.Name, ps, known, now)
			if len(evs) == 0 {
				continue
			}
			for _, ev := range evs {
				if ev.Resolved {
					logf("alert: %s: %s", ev.Host, cleared(ev))
				} else {
					logf("alert: %s: %s", ev.Host, ev.Text)
				}
			}
			sctx, cancel := context.WithTimeout(ctx, 30*time.Second)
			err := n.Notify(sctx, target.Name, evs)
			cancel()
			if err != nil {
				logf("alert: %s: %v (will retry problems)", target.Name, err)
				evs = nil
			}
			if err := t.Sent(evs); err != nil {
				logf("alert: saving state: %v", err)
			}
		}
		if err := t.Save(); err != nil {
			logf("alert: saving state: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

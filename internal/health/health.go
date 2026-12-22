// Package health reports a host's failed systemd units and the state of
// the units its configuration says to watch (services.fleet-agent.watch).
package health

import (
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"slices"
	"strconv"
	"strings"
)

// Unit is one system unit's state, from systemctl show.
type Unit struct {
	Unit        string `json:"unit"`
	Description string `json:"description,omitempty"`
	// LoadState is "loaded", or "not-found" for a watched unit the
	// system doesn't have (a typo, or a service turned off).
	LoadState   string `json:"loadState"`
	ActiveState string `json:"activeState"`
	SubState    string `json:"subState,omitempty"`
	// Result is how the last run ended: success, exit-code, signal, ...
	Result string `json:"result,omitempty"`
	// Changed is when ActiveState last changed, unix seconds; 0 if never.
	Changed int64 `json:"changed,omitempty"`
}

// OK is whether a watched unit is as it should be: running, or a oneshot
// whose last run succeeded (it reads inactive between runs).
func (u Unit) OK() bool {
	switch u.ActiveState {
	case "active", "reloading", "refreshing":
		return true
	case "inactive":
		return u.LoadState == "loaded" && u.Result == "success" && u.Changed > 0
	}
	return false
}

type Health struct {
	// Failed is every unit in the failed state, watched or not.
	Failed []Unit `json:"failed"`
	// Watched is the watched units, in the configuration's order.
	Watched []Unit `json:"watched"`
}

// Run runs a command and returns its stdout; a variable for tests.
var Run = func(ctx context.Context, name string, args ...string) ([]byte, error) {
	return exec.CommandContext(ctx, name, args...).Output()
}

// Check asks systemd for the failed units and the watched ones.
func Check(ctx context.Context, watch []string) (Health, error) {
	out, err := Run(ctx, "systemctl", "list-units", "--failed", "--all", "--plain", "--no-pager", "--output=json")
	if err != nil {
		return Health{}, fmt.Errorf("systemctl list-units --failed: %w", err)
	}
	var listed []struct {
		Unit string `json:"unit"`
	}
	if err := json.Unmarshal(out, &listed); err != nil {
		return Health{}, fmt.Errorf("systemctl list-units --failed: %w", err)
	}
	failed := make([]string, 0, len(listed))
	for _, l := range listed {
		failed = append(failed, l.Unit)
	}

	names := slices.Concat(watch, failed)
	h := Health{Failed: []Unit{}, Watched: []Unit{}}
	if len(names) == 0 {
		return h, nil
	}
	out, err = Run(ctx, "systemctl", append([]string{"show", "--timestamp=unix", "--no-pager",
		"--property=Id,Description,LoadState,ActiveState,SubState,Result,StateChangeTimestamp", "--"}, names...)...)
	if err != nil {
		return Health{}, fmt.Errorf("systemctl show: %w", err)
	}
	units := parseShow(string(out))
	if len(units) != len(names) {
		return Health{}, fmt.Errorf("systemctl show: %d units for %d names", len(units), len(names))
	}
	for i, u := range units {
		// A unit that isn't loaded reports an empty Id on some versions.
		if u.Unit == "" {
			u.Unit = names[i]
		}
		if i < len(watch) {
			h.Watched = append(h.Watched, u)
		} else if u.ActiveState == "failed" { // it may have recovered meanwhile
			h.Failed = append(h.Failed, u)
		}
	}
	return h, nil
}

// parseShow reads systemctl show's output for several units: one block of
// Key=value lines each, separated by blank lines.
func parseShow(out string) []Unit {
	var units []Unit
	var cur *Unit
	for line := range strings.Lines(out) {
		line = strings.TrimRight(line, "\n")
		if line == "" {
			cur = nil
			continue
		}
		if cur == nil {
			units = append(units, Unit{})
			cur = &units[len(units)-1]
		}
		k, v, _ := strings.Cut(line, "=")
		switch k {
		case "Id":
			cur.Unit = v
		case "Description":
			cur.Description = v
		case "LoadState":
			cur.LoadState = v
		case "ActiveState":
			cur.ActiveState = v
		case "SubState":
			cur.SubState = v
		case "Result":
			cur.Result = v
		case "StateChangeTimestamp":
			cur.Changed, _ = strconv.ParseInt(strings.TrimPrefix(v, "@"), 10, 64)
		}
	}
	return units
}

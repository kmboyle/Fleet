// Package action starts the systemd units a host's configuration lets
// Fleet start (services.fleet-agent.actions, and fleet-switch@ for
// rollbacks) and follows their logs.
//
// The agent stays unprivileged: it asks systemd like any user would, and
// the module's polkit rule is what lets exactly these units through.
package action

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
)

type Action struct {
	Unit        string `json:"unit"`
	Description string `json:"description"`
}

// Load reads the module's actions file: {"upgrade": {"unit": ..., "description": ...}}.
func Load(path string) (map[string]Action, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var actions map[string]Action
	if err := json.Unmarshal(b, &actions); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	for name, a := range actions {
		if a.Unit == "" {
			return nil, fmt.Errorf("%s: action %q has no unit", path, name)
		}
	}
	return actions, nil
}

// killed reports whether a command ended by a signal rather than an exit.
func killed(err error) bool {
	var ee *exec.ExitError
	return errors.As(err, &ee) && !ee.Exited()
}

// SwitchUnit is the module's unit that switches to a generation.
func SwitchUnit(generation int) string {
	return "fleet-switch@" + strconv.Itoa(generation) + ".service"
}

// shutdown matches the targets that take the host down, as the UI's
// dangerous() does.
var shutdown = regexp.MustCompile(`^(reboot|poweroff|halt|kexec|soft-reboot)\.target$`)

// Start queues a start job and returns without waiting for it: an upgrade
// takes minutes, and a reboot never comes back. A shutdown target is
// started the way `systemctl reboot` starts it, so a later job can't
// cancel it halfway down.
func Start(ctx context.Context, unit string) error {
	args := []string{"start", "--no-block", "--no-ask-password"}
	if shutdown.MatchString(unit) {
		args = append(args, "--job-mode=replace-irreversibly")
	}
	out, err := exec.CommandContext(ctx, "systemctl", append(args, unit)...).CombinedOutput()
	if err != nil && shutdown.MatchString(unit) && killed(err) {
		// The shutdown it queued is stopping the agent, systemctl with it.
		return nil
	}
	if err != nil {
		return fmt.Errorf("systemctl start %s: %w: %s", unit, err, bytes.TrimSpace(out))
	}
	return nil
}

type State struct {
	// ActiveState is systemd's: active, activating, inactive, failed, ...
	ActiveState string `json:"activeState"`
	// Result is how the last run ended: success, exit-code, ...
	Result string `json:"result,omitempty"`
	// Changed is when ActiveState last changed, in unix seconds, so a
	// caller can tell a run it started from the one before.
	Changed int64 `json:"changed,omitempty"`
	// Boot is the host's boot ID. A reboot target never reports itself
	// active (the host goes down first), so a new boot ID is how a caller
	// knows it went through.
	Boot string `json:"boot,omitempty"`
}

// BootIDPath is the kernel's ID of the current boot; a variable for tests.
var BootIDPath = "/proc/sys/kernel/random/boot_id"

// BootID is the current boot's ID, or "" if the kernel won't say.
func BootID() string {
	b, err := os.ReadFile(BootIDPath)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func Status(ctx context.Context, unit string) (State, error) {
	out, err := exec.CommandContext(ctx, "systemctl", "show", unit, "--timestamp=unix",
		"--property=ActiveState,Result,StateChangeTimestamp").Output()
	if err != nil {
		return State{}, fmt.Errorf("systemctl show %s: %w", unit, err)
	}
	s := State{Boot: BootID()}
	for line := range strings.Lines(string(out)) {
		k, v, _ := strings.Cut(strings.TrimSpace(line), "=")
		switch k {
		case "ActiveState":
			s.ActiveState = v
		case "Result":
			s.Result = v
		case "StateChangeTimestamp":
			// "@1734400000"; empty for a unit that never ran.
			s.Changed, _ = strconv.ParseInt(strings.TrimPrefix(v, "@"), 10, 64)
		}
	}
	// systemd unloads a template instance (fleet-build@, fleet-deploy@,
	// fleet-switch@) once it ends well, and a reloaded unit has no
	// StateChangeTimestamp: take the time of its last journal entry, so a
	// finished run still reads as newer than its start.
	if s.Changed == 0 && (s.ActiveState == "inactive" || s.ActiveState == "failed") {
		s.Changed = lastLogged(ctx, unit)
	}
	return s, nil
}

// lastLogged is the time of the unit's newest journal entry, in unix
// seconds; 0 if it has none.
func lastLogged(ctx context.Context, unit string) int64 {
	out, err := exec.CommandContext(ctx, "journalctl", "--unit="+unit, "--lines=1",
		"--output=json", "--output-fields=MESSAGE", "--quiet", "--no-pager").Output()
	if err != nil {
		return 0 // journalctl fails when no entry matches the unit
	}
	return parseRealtime(out)
}

// parseRealtime reads __REALTIME_TIMESTAMP (microseconds, as a string)
// from one journalctl JSON entry.
func parseRealtime(entry []byte) int64 {
	var e struct {
		Realtime string `json:"__REALTIME_TIMESTAMP"`
	}
	if json.Unmarshal(bytes.TrimSpace(entry), &e) != nil {
		return 0
	}
	us, err := strconv.ParseInt(e.Realtime, 10, 64)
	if err != nil {
		return 0
	}
	return us / 1_000_000
}

// Follow writes the unit's journal as server-sent events, one journal
// entry (journalctl's JSON) per event, until ctx ends or a write fails
// (the client went away). since is in unix seconds; 0 starts from the
// last 100 lines.
func Follow(ctx context.Context, w io.Writer, flush func() error, unit string, since int64) error {
	args := []string{"--follow", "--unit=" + unit, "--output=json",
		"--output-fields=MESSAGE,PRIORITY"}
	if since > 0 {
		args = append(args, "--since=@"+strconv.FormatInt(since, 10))
	} else {
		args = append(args, "--lines=100")
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := exec.CommandContext(ctx, "journalctl", args...)
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	defer func() {
		cancel()
		cmd.Wait()
	}()
	// A comment, so the client sees the stream open before the first entry.
	if _, err := io.WriteString(w, ": following "+unit+"\n\n"); err != nil {
		return nil
	}
	if flush() != nil {
		return nil
	}
	sc := bufio.NewScanner(out)
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		if _, err := fmt.Fprintf(w, "data: %s\n\n", sc.Bytes()); err != nil {
			break
		}
		if flush() != nil {
			break
		}
	}
	return nil
}

// Package upgrade reports how a host's unattended upgrades
// (system.autoUpgrade, which runs nixos-upgrade.service from a timer) are
// going.
//
// The last run comes from the journal rather than from `systemctl show`:
// with allowReboot an upgrade often ends in a reboot, and systemd forgets
// a unit's result across boots.
//
// systemd normally logs a unit's lifecycle with structured fields
// (MESSAGE_ID, UNIT, INVOCATION_ID). Where PID 1 logs to the kernel ring
// buffer instead (LogTarget=kmsg, as on NixOS-WSL), only the text arrives,
// so that is read as a fallback.
package upgrade

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
)

const (
	Service = "nixos-upgrade.service"
	Timer   = "nixos-upgrade.timer"
)

// Message IDs systemd logs for a unit's lifecycle (sd-messages.h).
const (
	msgStarting = "7d4958e842da4a758f6c1cdc7b36dcc5"
	msgSuccess  = "7ad2d189f7e94e70a38c781354912448" // "Deactivated successfully."
	msgFailure  = "d9b373ed55a64feb8242e02dbe79a49c" // "Failed with result 'exit-code'."
	msgExited   = "98e322203f7a4ed290d09fe03c09fe15" // "Main process exited, code=exited, status=1/FAILURE"
)

type Status struct {
	// Enabled is false when the host has no upgrade timer; the rest is
	// then empty.
	Enabled bool  `json:"enabled"`
	Last    *Run  `json:"last"`              // nil when the journal holds no run
	NextRun int64 `json:"nextRun,omitempty"` // unix seconds
}

type Run struct {
	Started  int64 `json:"started,omitempty"`  // unix seconds
	Finished int64 `json:"finished,omitempty"` // unix seconds; 0 until it ends
	// Result is "success", "running", "interrupted" (its boot ended before
	// it did), or systemd's name for the failure: "exit-code", "timeout",
	// "signal", ...
	Result     string `json:"result"`
	ExitStatus *int   `json:"exitStatus,omitempty"`
}

// Read asks systemd about the timer and the journal about the last run.
func Read(ctx context.Context) (*Status, error) {
	timer, err := run(ctx, "systemctl", "show", Timer, "--timestamp=unix",
		"--property=LoadState,NextElapseUSecRealtime")
	if err != nil {
		return nil, err
	}
	props := parseProps(timer)
	if props["LoadState"] != "loaded" {
		return &Status{}, nil
	}
	s := &Status{Enabled: true, NextRun: parseTimestamp(props["NextElapseUSecRealtime"])}

	journal, err := run(ctx, "journalctl", "--reverse", "--lines=50", "--output=json",
		"--output-fields=MESSAGE_ID,INVOCATION_ID,UNIT_RESULT,EXIT_STATUS,_BOOT_ID",
		"UNIT="+Service,
		"MESSAGE_ID="+msgStarting, "MESSAGE_ID="+msgSuccess,
		"MESSAGE_ID="+msgFailure, "MESSAGE_ID="+msgExited)
	if err != nil {
		return nil, err
	}
	boot := bootID()
	if s.Last, err = lastRun(journal, boot); err != nil || s.Last != nil {
		return s, err
	}

	out, err := run(ctx, "systemctl", "show", Service, "--property=Description", "--value")
	if err != nil {
		return nil, err
	}
	desc := strings.TrimSpace(string(out))
	text, err := run(ctx, "journalctl", "--reverse", "--lines=20", "--output=json",
		"--output-fields=MESSAGE,_BOOT_ID",
		"SYSLOG_IDENTIFIER=systemd", "_TRANSPORT=kernel",
		"--grep=^("+regexp.QuoteMeta(Service)+": |Starting "+regexp.QuoteMeta(desc)+`\.\.\.$)`)
	if err != nil {
		return nil, err
	}
	s.Last, err = lastRunText(text, desc, boot)
	return s, err
}

type entry struct {
	MessageID    string `json:"MESSAGE_ID"`
	InvocationID string `json:"INVOCATION_ID"`
	Result       string `json:"UNIT_RESULT"`
	ExitStatus   string `json:"EXIT_STATUS"`
	BootID       string `json:"_BOOT_ID"`
	Realtime     string `json:"__REALTIME_TIMESTAMP"` // microseconds
	Message      string `json:"MESSAGE"`              // only for lastRunText
}

// lastRun pieces together the newest invocation from journal entries,
// newest first.
func lastRun(journal []byte, boot string) (*Run, error) {
	var r *Run
	var id, runBoot string
	sc := bufio.NewScanner(bytes.NewReader(journal))
	for sc.Scan() {
		var e entry
		if err := json.Unmarshal(sc.Bytes(), &e); err != nil {
			return nil, fmt.Errorf("journalctl output: %w", err)
		}
		if r == nil {
			r = &Run{Result: "running"}
			id, runBoot = e.InvocationID, e.BootID
		}
		if e.InvocationID != id {
			break
		}
		at, _ := strconv.ParseInt(e.Realtime, 10, 64)
		at /= 1e6
		switch e.MessageID {
		case msgStarting:
			r.Started = at
		case msgSuccess:
			r.Finished, r.Result = at, "success"
		case msgFailure:
			r.Finished, r.Result = at, e.Result
		case msgExited:
			if n, err := strconv.Atoi(e.ExitStatus); err == nil {
				r.ExitStatus = &n
			}
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if r != nil && r.Finished == 0 && boot != "" && runBoot != boot {
		r.Result = "interrupted"
	}
	return r, nil
}

var (
	failedText = regexp.MustCompile(`^` + regexp.QuoteMeta(Service) + `: Failed with result '([^']+)'\.$`)
	exitedText = regexp.MustCompile(`^` + regexp.QuoteMeta(Service) + `: Main process exited, code=exited, status=(\d+)/`)
)

// lastRunText is lastRun for systemd's plain-text messages, newest first:
// the newest run is everything back to its "Starting <description>...".
func lastRunText(journal []byte, desc, boot string) (*Run, error) {
	var r *Run
	var runBoot string
	sc := bufio.NewScanner(bytes.NewReader(journal))
	for sc.Scan() {
		var e entry
		if err := json.Unmarshal(sc.Bytes(), &e); err != nil {
			return nil, fmt.Errorf("journalctl output: %w", err)
		}
		if r == nil {
			r = &Run{Result: "running"}
			runBoot = e.BootID
		}
		at, _ := strconv.ParseInt(e.Realtime, 10, 64)
		at /= 1e6
		switch msg := e.Message; {
		case msg == "Starting "+desc+"...":
			r.Started = at
		case msg == Service+": Deactivated successfully.":
			r.Finished, r.Result = at, "success"
		case failedText.MatchString(msg):
			r.Finished, r.Result = at, failedText.FindStringSubmatch(msg)[1]
		case exitedText.MatchString(msg):
			n, _ := strconv.Atoi(exitedText.FindStringSubmatch(msg)[1])
			r.ExitStatus = &n
		}
		if r.Started != 0 {
			break
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if r != nil && r.Finished == 0 && boot != "" && runBoot != boot {
		r.Result = "interrupted"
	}
	return r, nil
}

// bootID is this boot's ID as the journal writes it: no dashes.
func bootID() string {
	b, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		return ""
	}
	return strings.ReplaceAll(strings.TrimSpace(string(b)), "-", "")
}

// parseProps reads `systemctl show` output: one Key=value per line.
func parseProps(out []byte) map[string]string {
	props := map[string]string{}
	for line := range strings.Lines(string(out)) {
		if k, v, ok := strings.Cut(strings.TrimSpace(line), "="); ok {
			props[k] = v
		}
	}
	return props
}

// parseTimestamp reads a --timestamp=unix value ("@1797224400"); empty
// means never.
func parseTimestamp(v string) int64 {
	n, _ := strconv.ParseInt(strings.TrimPrefix(v, "@"), 10, 64)
	return n
}

func run(ctx context.Context, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("%s %s: %w: %s", name, strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return out, nil
}

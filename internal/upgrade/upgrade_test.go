package upgrade

import "testing"

// Newest first, as `journalctl --reverse` prints them.
const failed = `{"MESSAGE_ID":"d9b373ed55a64feb8242e02dbe79a49c","INVOCATION_ID":"b","UNIT_RESULT":"exit-code","_BOOT_ID":"boot2","__REALTIME_TIMESTAMP":"1797000300000000"}
{"MESSAGE_ID":"98e322203f7a4ed290d09fe03c09fe15","INVOCATION_ID":"b","EXIT_STATUS":"1","_BOOT_ID":"boot2","__REALTIME_TIMESTAMP":"1797000299000000"}
{"MESSAGE_ID":"7d4958e842da4a758f6c1cdc7b36dcc5","INVOCATION_ID":"b","_BOOT_ID":"boot2","__REALTIME_TIMESTAMP":"1797000000000000"}
`

const succeeded = `{"MESSAGE_ID":"7ad2d189f7e94e70a38c781354912448","INVOCATION_ID":"a","_BOOT_ID":"boot1","__REALTIME_TIMESTAMP":"1796000300000000"}
{"MESSAGE_ID":"7d4958e842da4a758f6c1cdc7b36dcc5","INVOCATION_ID":"a","_BOOT_ID":"boot1","__REALTIME_TIMESTAMP":"1796000000000000"}
`

func TestLastRun(t *testing.T) {
	tests := []struct {
		name, journal, boot string
		want                Run
		exit                int // -1: none
	}{
		{"failed", failed + succeeded, "boot2", Run{Started: 1797000000, Finished: 1797000300, Result: "exit-code"}, 1},
		// With allowReboot the success is logged just before the reboot.
		{"succeeded last boot", succeeded, "boot2", Run{Started: 1796000000, Finished: 1796000300, Result: "success"}, -1},
		{"running", `{"MESSAGE_ID":"7d4958e842da4a758f6c1cdc7b36dcc5","INVOCATION_ID":"c","_BOOT_ID":"boot3","__REALTIME_TIMESTAMP":"1798000000000000"}`,
			"boot3", Run{Started: 1798000000, Result: "running"}, -1},
		{"interrupted", `{"MESSAGE_ID":"7d4958e842da4a758f6c1cdc7b36dcc5","INVOCATION_ID":"c","_BOOT_ID":"boot3","__REALTIME_TIMESTAMP":"1798000000000000"}`,
			"boot4", Run{Started: 1798000000, Result: "interrupted"}, -1},
	}
	for _, tt := range tests {
		r, err := lastRun([]byte(tt.journal), tt.boot)
		if err != nil {
			t.Fatalf("%s: %v", tt.name, err)
		}
		if r == nil {
			t.Fatalf("%s: no run", tt.name)
		}
		got := *r
		got.ExitStatus = nil
		if got != tt.want {
			t.Errorf("%s: got %+v, want %+v", tt.name, got, tt.want)
		}
		switch {
		case tt.exit < 0 && r.ExitStatus != nil:
			t.Errorf("%s: exit status %d, want none", tt.name, *r.ExitStatus)
		case tt.exit >= 0 && (r.ExitStatus == nil || *r.ExitStatus != tt.exit):
			t.Errorf("%s: exit status %v, want %d", tt.name, r.ExitStatus, tt.exit)
		}
	}
}

func TestLastRunEmpty(t *testing.T) {
	r, err := lastRun(nil, "boot")
	if err != nil || r != nil {
		t.Errorf("got %+v, %v; want nil, nil", r, err)
	}
}

func TestParseProps(t *testing.T) {
	p := parseProps([]byte("LoadState=loaded\nNextElapseUSecRealtime=@1797224400\n"))
	if p["LoadState"] != "loaded" || parseTimestamp(p["NextElapseUSecRealtime"]) != 1797224400 {
		t.Errorf("got %v", p)
	}
	if parseTimestamp("") != 0 {
		t.Error("empty timestamp should be 0")
	}
}

// As NixOS-WSL logs them (PID 1 with LogTarget=kmsg): text only, newest
// first, as `journalctl --reverse --grep` prints them.
const failedKmsg = `{"MESSAGE":"nixos-upgrade.service: Consumed 4.115s CPU time over 5.183s wall clock time.","_BOOT_ID":"boot2","__REALTIME_TIMESTAMP":"1797147783586598"}
{"MESSAGE":"nixos-upgrade.service: Failed with result 'exit-code'.","_BOOT_ID":"boot2","__REALTIME_TIMESTAMP":"1797147783583449"}
{"MESSAGE":"nixos-upgrade.service: Main process exited, code=exited, status=1/FAILURE","_BOOT_ID":"boot2","__REALTIME_TIMESTAMP":"1797147783583173"}
{"MESSAGE":"Starting NixOS Upgrade...","_BOOT_ID":"boot2","__REALTIME_TIMESTAMP":"1797147778406773"}
`

const succeededKmsg = `{"MESSAGE":"nixos-upgrade.service: Deactivated successfully.","_BOOT_ID":"boot1","__REALTIME_TIMESTAMP":"1796000300000000"}
{"MESSAGE":"Starting NixOS Upgrade...","_BOOT_ID":"boot1","__REALTIME_TIMESTAMP":"1796000000000000"}
`

func TestLastRunText(t *testing.T) {
	tests := []struct {
		name, journal, boot string
		want                Run
		exit                int // -1: none
	}{
		{"failed", failedKmsg + succeededKmsg, "boot2", Run{Started: 1797147778, Finished: 1797147783, Result: "exit-code"}, 1},
		{"succeeded", succeededKmsg + failedKmsg, "boot1", Run{Started: 1796000000, Finished: 1796000300, Result: "success"}, -1},
		{"running", `{"MESSAGE":"Starting NixOS Upgrade...","_BOOT_ID":"boot3","__REALTIME_TIMESTAMP":"1798000000000000"}` + "\n" + failedKmsg,
			"boot3", Run{Started: 1798000000, Result: "running"}, -1},
		{"interrupted", `{"MESSAGE":"Starting NixOS Upgrade...","_BOOT_ID":"boot3","__REALTIME_TIMESTAMP":"1798000000000000"}`,
			"boot4", Run{Started: 1798000000, Result: "interrupted"}, -1},
	}
	for _, tt := range tests {
		r, err := lastRunText([]byte(tt.journal), "NixOS Upgrade", tt.boot)
		if err != nil {
			t.Fatalf("%s: %v", tt.name, err)
		}
		if r == nil {
			t.Fatalf("%s: no run", tt.name)
		}
		got := *r
		got.ExitStatus = nil
		if got != tt.want {
			t.Errorf("%s: got %+v, want %+v", tt.name, got, tt.want)
		}
		switch {
		case tt.exit < 0 && r.ExitStatus != nil:
			t.Errorf("%s: exit status %d, want none", tt.name, *r.ExitStatus)
		case tt.exit >= 0 && (r.ExitStatus == nil || *r.ExitStatus != tt.exit):
			t.Errorf("%s: exit status %v, want %d", tt.name, r.ExitStatus, tt.exit)
		}
	}
	if r, err := lastRunText(nil, "NixOS Upgrade", "boot"); err != nil || r != nil {
		t.Errorf("empty: got %+v, %v; want nil, nil", r, err)
	}
}

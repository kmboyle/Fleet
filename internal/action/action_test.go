package action

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestParseRealtime(t *testing.T) {
	for _, c := range []struct {
		in   string
		want int64
	}{
		{`{"__REALTIME_TIMESTAMP":"1797777987123456","MESSAGE":"Finished."}` + "\n", 1797777987},
		{``, 0},
		{`{"MESSAGE":"x"}`, 0},
		{`not json`, 0},
	} {
		if got := parseRealtime([]byte(c.in)); got != c.want {
			t.Errorf("parseRealtime(%q) = %d, want %d", c.in, got, c.want)
		}
	}
}

func TestBootID(t *testing.T) {
	p := filepath.Join(t.TempDir(), "boot_id")
	os.WriteFile(p, []byte("0360d3a9-ffa1-4940-856a-f15328baeb48\n"), 0o644)
	defer func(old string) { BootIDPath = old }(BootIDPath)
	BootIDPath = p
	if got := BootID(); got != "0360d3a9-ffa1-4940-856a-f15328baeb48" {
		t.Errorf("BootID() = %q", got)
	}
	BootIDPath = filepath.Join(t.TempDir(), "missing")
	if got := BootID(); got != "" {
		t.Errorf("BootID() without the file = %q", got)
	}
}

func TestShutdownTargets(t *testing.T) {
	for unit, want := range map[string]bool{
		"reboot.target": true, "poweroff.target": true, "kexec.target": true,
		"soft-reboot.target": true, "nixos-upgrade.service": false,
		"reboot.service": false, "multi-user.target": false,
	} {
		if got := shutdown.MatchString(unit); got != want {
			t.Errorf("shutdown(%s) = %v", unit, got)
		}
	}
}

func TestKilled(t *testing.T) {
	err := exec.Command("sh", "-c", "kill -TERM $$").Run()
	if !killed(err) {
		t.Errorf("killed(%v) = false", err)
	}
	if err := exec.Command("false").Run(); killed(err) {
		t.Errorf("killed(%v) = true for an exit", err)
	}
}

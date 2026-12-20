package nixos

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// fakeSystem makes a directory shaped like a NixOS system closure.
func fakeSystem(t *testing.T, root, name, version, kernel string) string {
	t.Helper()
	sys := filepath.Join(root, "store", name)
	k := filepath.Join(root, "store", "ffffffffffffffffffffffffffffffff-linux-"+kernel)
	os.MkdirAll(sys, 0o755)
	os.MkdirAll(k, 0o755)
	os.WriteFile(filepath.Join(sys, "nixos-version"), []byte(version+"\n"), 0o644)
	os.Symlink(filepath.Join(k, "bzImage"), filepath.Join(sys, "kernel"))
	return sys
}

func TestRead(t *testing.T) {
	root := t.TempDir()
	old := fakeSystem(t, root, "old", "26.11.20261001.aaaaaaa", "6.18.50")
	mid := fakeSystem(t, root, "mid", "26.11.20261010.bbbbbbb", "6.18.58")
	cur := fakeSystem(t, root, "cur", "26.11.20261023.3ec6363", "6.18.58")
	gone := fakeSystem(t, root, "gone", "26.11.20260901.ccccccc", "6.18.40")

	profiles := filepath.Join(root, "profiles")
	os.MkdirAll(profiles, 0o755)
	for n, target := range map[string]string{"7": old, "8": mid, "10": cur} {
		os.Symlink(target, filepath.Join(profiles, "system-"+n+"-link"))
	}
	os.Symlink(filepath.Join(root, "store", "collected"), filepath.Join(profiles, "system-6-link"))
	os.Symlink("system-10-link", filepath.Join(profiles, "system"))
	os.Symlink(mid, filepath.Join(root, "running"))
	os.Symlink(gone, filepath.Join(root, "booted"))
	os.WriteFile(filepath.Join(root, "uptime"), []byte("12345.67 999.0\n"), 0o644)
	// Created is the link's own time, not its target's.
	linkInfo, _ := os.Lstat(filepath.Join(profiles, "system-10-link"))
	old10 := time.Unix(1700000000, 0)
	os.Chtimes(cur, old10, old10)

	h, err := Read(Paths{
		Profiles: profiles,
		Running:  filepath.Join(root, "running"),
		Booted:   filepath.Join(root, "booted"),
		Uptime:   filepath.Join(root, "uptime"),
	})
	if err != nil {
		t.Fatal(err)
	}

	var nums []int
	for _, g := range h.Generations {
		nums = append(nums, g.Number)
	}
	// Numeric order (10 after 8), and the dangling 6 skipped.
	if len(nums) != 3 || nums[0] != 7 || nums[1] != 8 || nums[2] != 10 {
		t.Fatalf("generations = %v", nums)
	}
	g8, g10 := h.Generations[1], h.Generations[2]
	if !g8.Running || g8.Current || !g10.Current || g10.Running {
		t.Errorf("running/current flags wrong: 8=%+v 10=%+v", g8, g10)
	}
	if g10.Kernel != "6.18.58" || g10.NixpkgsRev != "3ec6363" {
		t.Errorf("gen 10 = %+v", g10.System)
	}
	if g10.Created != linkInfo.ModTime().Unix() {
		t.Errorf("created = %d, want the link's time %d", g10.Created, linkInfo.ModTime().Unix())
	}
	if h.BootedGeneration != nil || h.Booted.Kernel != "6.18.40" {
		t.Errorf("booted = %+v (generation %v)", h.Booted, h.BootedGeneration)
	}
	if h.UptimeSec != 12345 {
		t.Errorf("uptime = %d", h.UptimeSec)
	}

	if p, _ := h.Resolve("10"); p != cur {
		t.Errorf("Resolve(10) = %s", p)
	}
	if p, _ := h.Resolve("booted"); p != gone {
		t.Errorf("Resolve(booted) = %s", p)
	}
	if _, err := h.Resolve("9"); err == nil {
		t.Error("Resolve(9) found a generation that doesn't exist")
	}
}

func TestParseConfigRev(t *testing.T) {
	script := func(json string) []byte {
		return []byte("#! /bin/bash\ncase \"$1\" in\n  --json)\n    cat <<'EOF'\n" + json + "\nEOF\n    ;;\nesac\n")
	}
	const rev = "a9eae39f262afe950b26e5b028e8ca199bc117f5"
	for _, c := range []struct {
		in    []byte
		rev   string
		dirty bool
	}{
		{script(`{"nixosVersion":"27.05","configurationRevision":"` + rev + `"}`), rev, false},
		{script(`{"configurationRevision":"` + rev + `-dirty"}`), rev, true},
		{script(`{"configurationRevision":"dirty"}`), "", true},
		{script(`{"nixosVersion":"27.05"}`), "", false},
		{[]byte("no heredoc"), "", false},
		{script(`not json`), "", false},
	} {
		r, d := parseConfigRev(c.in)
		if r != c.rev || d != c.dirty {
			t.Errorf("parseConfigRev(%q) = %q, %v; want %q, %v", c.in, r, d, c.rev, c.dirty)
		}
	}
}

func TestReadSystemConfig(t *testing.T) {
	root := t.TempDir()
	sys := fakeSystem(t, root, "sys", "26.11.20261023.3ec6363", "6.18.58")
	if s, err := ReadSystem(sys); err != nil || s.ConfigRevCount != 0 || s.ConfigCommitted != 0 {
		t.Fatalf("without config.json: %+v, %v", s, err)
	}
	// etc is a link to the etc derivation's tree, as in a real system.
	etc := filepath.Join(root, "store", "etc", "etc")
	os.MkdirAll(filepath.Join(etc, "fleet"), 0o755)
	os.WriteFile(filepath.Join(etc, "fleet", "config.json"),
		[]byte(`{"rev": "16521b1d46590111d29df0f779cfb8263af961af", "revCount": 321, "lastModified": 1797808627}`), 0o644)
	os.Symlink(etc, filepath.Join(sys, "etc"))
	s, err := ReadSystem(sys)
	if err != nil || s.ConfigRevCount != 321 || s.ConfigCommitted != 1797808627 {
		t.Fatalf("got %+v, %v", s, err)
	}
}

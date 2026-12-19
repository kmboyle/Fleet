package deploy

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

const (
	revA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	revB = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	revC = "cccccccccccccccccccccccccccccccccccccccc"
)

func TestUnit(t *testing.T) {
	for unit, want := range map[string]bool{
		BuildUnit("head"):                    true,
		BuildUnit(revA):                      true,
		DeployUnit(revA):                     true,
		DeployUnit("head"):                   false,
		BuildUnit(strings.ToUpper(revA)):     false,
		BuildUnit(revA[:12]):                 false,
		"fleet-build@head.service; rm -rf /": false,
		"fleet-build@head.socket":            false,
		"nixos-upgrade.service":              false,
	} {
		if got := Unit(unit); got != want {
			t.Errorf("Unit(%q) = %v, want %v", unit, got, want)
		}
	}
}

func TestParseActivation(t *testing.T) {
	text := `would stop the following units: old.service
would NOT stop the following changed units: display-manager.service
would activate the configuration...
would restart systemd
would reload the following units: dbus.service
would restart the following units: fleet-agent.service, nginx.service
would start the following units: new.service, new.timer
`
	a := ParseActivation(text)
	want := map[string][]string{
		"stop":     {"old.service"},
		"NOT stop": {"display-manager.service"},
		"reload":   {"dbus.service"},
		"restart":  {"fleet-agent.service", "nginx.service"},
		"start":    {"new.service", "new.timer"},
	}
	for verb, units := range want {
		if !slices.Equal(a.Units[verb], units) {
			t.Errorf("%s: got %v, want %v", verb, a.Units[verb], units)
		}
	}
	if len(a.Units) != len(want) || a.Text != text {
		t.Errorf("got %+v", a)
	}
}

func TestList(t *testing.T) {
	dir := t.TempDir()
	sys := filepath.Join(t.TempDir(), "system")
	os.MkdirAll(sys, 0o755)
	os.WriteFile(filepath.Join(sys, "nixos-version"), []byte("27.05.20261215.0e38b80\n"), 0o644)

	build := func(rev string, at time.Time, meta string) {
		base := filepath.Join(dir, rev)
		os.Symlink(sys, base)
		os.WriteFile(base+".activate", []byte("would restart the following units: a.service\n"), 0o644)
		os.WriteFile(base+".json", []byte(meta), 0o644)
		os.Chtimes(base+".json", at, at)
	}
	build(revA, time.Unix(1000, 0), `{"lastModified": 900, "url": "github:o/r?rev=`+revA+`", "revision": "`+revA+`"}`)
	build(revB, time.Unix(2000, 0), `{"lastModified": 1900}`)
	// Unfinished: no metadata yet.
	os.Symlink(sys, filepath.Join(dir, revC))
	// Its system was collected.
	os.Symlink(filepath.Join(dir, "gone"), filepath.Join(dir, "dddddddddddddddddddddddddddddddddddddddd"))
	os.WriteFile(filepath.Join(dir, "dddddddddddddddddddddddddddddddddddddddd.json"), []byte(`{}`), 0o644)

	builds, err := List(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(builds) != 2 || builds[0].Rev != revB || builds[1].Rev != revA {
		t.Fatalf("got %+v", builds)
	}
	a := builds[1]
	if a.Built != 1000 || a.LastModified != 900 || a.Path != sys || a.NixpkgsRev != "0e38b80" ||
		!slices.Equal(a.Activation.Units["restart"], []string{"a.service"}) {
		t.Errorf("got %+v", a)
	}

	if b, err := List(filepath.Join(dir, "missing")); err != nil || len(b) != 0 {
		t.Errorf("missing dir: %v, %v", b, err)
	}
	if _, err := Get(dir, "../etc"); err == nil {
		t.Error("Get took a bad revision")
	}
}

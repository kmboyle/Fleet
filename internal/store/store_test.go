package store

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestParseName(t *testing.T) {
	tests := []struct {
		in   string
		want Name
	}{
		{"00fs4zz9c0jjcvs62wg39b91dydz7zqb-libidn2-2.3.8", Name{"libidn2", "2.3.8", ""}},
		{"2lgg8jqyzjp60svh7kmp39kqwnig31p2-util-linux-2.42.4-bin", Name{"util-linux", "2.42.4", "bin"}},
		{"0vr3l0sxz3arj2jlk44wsp0f0m4b4yli-getent-glibc-2.44-57", Name{"getent-glibc", "2.44-57", ""}},
		{"9hx70cj8ja9v07ghlyrmpjhjl75vjr38-python3.14-secretstorage-3.5.0", Name{"python3.14-secretstorage", "3.5.0", ""}},
		{"ajsmcmjq4lcja04n8rscc9iy0p7sfzs4-nixos-system-kbznixhypr-26.11.20261023.3ec6363", Name{"nixos-system-kbznixhypr", "26.11.20261023.3ec6363", ""}},
		{"0ngwsx3g8q8xzc9ydg4fv863asgzb5nk-firmware", Name{"firmware", "", ""}},
		{"0ngwsx3g8q8xzc9ydg4fv863asgzb5nk-unit-dbus.service", Name{"unit-dbus.service", "", ""}},
		{"0ngwsx3g8q8xzc9ydg4fv863asgzb5nk-hello-man", Name{"hello", "", "man"}},
		{"linux-6.18.58", Name{"linux", "6.18.58", ""}}, // no hash
	}
	for _, tt := range tests {
		if got := ParseName(tt.in); got != tt.want {
			t.Errorf("ParseName(%q) = %+v, want %+v", tt.in, got, tt.want)
		}
	}
}

func TestDecodeBothFormats(t *testing.T) {
	v1 := `{"/nix/store/aaa-x-1": {"narSize": 10, "references": ["/nix/store/bbb-y-2"]}, "/nix/store/bbb-y-2": {"narSize": 5, "references": []}}`
	v2 := `{"version": 2, "storeDir": "/nix/store", "info": {"aaa-x-1": {"narSize": 10, "references": ["bbb-y-2"]}, "bbb-y-2": {"narSize": 5, "references": []}}}`
	for name, in := range map[string]string{"v1": v1, "v2": v2} {
		c, err := decode([]byte(in))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(c) != 2 || c.Size() != 15 || c["aaa-x-1"].References[0] != "bbb-y-2" {
			t.Errorf("%s: decoded %+v", name, c)
		}
	}
}

func TestDiskCache(t *testing.T) {
	dir, storeDir := t.TempDir(), t.TempDir()
	c := Closure{"aaa-x-1": {NarSize: 10, References: []string{"bbb-y-2"}}, "bbb-y-2": {NarSize: 5, References: []string{}}}
	s := New(dir)
	if err := writeCache(s.file("/nix/store/aaa-x-1"), c); err != nil {
		t.Fatal(err)
	}
	// Served from disk: nix is never asked about a path that doesn't exist.
	got, err := s.Closure(t.Context(), "/nix/store/aaa-x-1")
	if err != nil || got.Size() != 15 || got["aaa-x-1"].References[0] != "bbb-y-2" {
		t.Fatalf("got %+v, %v", got, err)
	}

	writeCache(s.file("/nix/store/ccc-z-3"), c)
	os.Mkdir(filepath.Join(storeDir, "aaa-x-1"), 0o755)
	if err := s.Prune(storeDir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(s.file("/nix/store/aaa-x-1")); err != nil {
		t.Errorf("pruned a live path: %v", err)
	}
	if _, err := os.Stat(s.file("/nix/store/ccc-z-3")); err == nil {
		t.Error("kept a collected path")
	}
}

func TestPackages(t *testing.T) {
	c := Closure{
		"2lgg8jqyzjp60svh7kmp39kqwnig31p2-util-linux-2.42.4-bin": {},
		"3lgg8jqyzjp60svh7kmp39kqwnig31p2-util-linux-2.42.4":     {},
		"4lgg8jqyzjp60svh7kmp39kqwnig31p2-curl-8.11.1":           {},
		"5lgg8jqyzjp60svh7kmp39kqwnig31p2-etc":                   {},
		"6lgg8jqyzjp60svh7kmp39kqwnig31p2-curl-8.10.0-dev":       {},
		// stand-ins for packages already listed
		"7lgg8jqyzjp60svh7kmp39kqwnig31p2-glibc-2.44-79":        {},
		"8lgg8jqyzjp60svh7kmp39kqwnig31p2-glibc-2.44-79-getent": {},
		"9lgg8jqyzjp60svh7kmp39kqwnig31p2-dbus-1":               {},
		"algg8jqyzjp60svh7kmp39kqwnig31p2-dbus-1.16.2":          {},
		// a wrapper whose package isn't there stays
		"blgg8jqyzjp60svh7kmp39kqwnig31p2-perl-5.42.3-env": {},
	}
	got := c.Packages()
	want := []Name{
		{"curl", "8.10.0", ""}, {"curl", "8.11.1", ""}, {"dbus", "1.16.2", ""},
		{"glibc", "2.44-79", ""}, {"perl", "5.42.3-env", ""}, {"util-linux", "2.42.4", ""},
	}
	if !slices.Equal(got, want) {
		t.Errorf("Packages() = %v, want %v", got, want)
	}
}

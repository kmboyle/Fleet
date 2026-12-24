package store

import (
	"cmp"
	"slices"
	"strings"
	"unicode"
)

// Name is a store path name split the way Nix splits derivation names.
type Name struct {
	Pname   string `json:"pname"`
	Version string `json:"version,omitempty"`
	Output  string `json:"output,omitempty"`
}

// outputs are the output names Nix appends to a path ("-bin", "-man").
var outputs = map[string]bool{
	"bin": true, "dev": true, "lib": true, "man": true, "doc": true, "info": true,
	"out": true, "debug": true, "static": true, "devdoc": true, "include": true,
	"modules": true, "python": true, "data": true, "sandbox": true,
}

// ParseName splits "<hash>-util-linux-2.42.4-bin" into util-linux, 2.42.4
// and bin. Like builtins.parseDrvName, the version starts at the first dash
// not followed by a letter, so "python3.14-secretstorage-3.5.0" is
// secretstorage 3.5.0 for python3.14.
func ParseName(base string) Name {
	// Store hashes are 32 base-32 characters and a dash.
	if len(base) > 33 && base[32] == '-' {
		base = base[33:]
	}
	for i := 0; i < len(base)-1; i++ {
		if base[i] == '-' && !unicode.IsLetter(rune(base[i+1])) {
			n := Name{Pname: base[:i], Version: base[i+1:]}
			if j := strings.LastIndexByte(n.Version, '-'); j >= 0 && outputs[n.Version[j+1:]] {
				n.Output = n.Version[j+1:]
				n.Version = n.Version[:j]
			}
			return n
		}
	}
	// No version: "etc", "unit-dbus.service", "firefox-man"?
	if j := strings.LastIndexByte(base, '-'); j >= 0 && outputs[base[j+1:]] {
		return Name{Pname: base[:j], Output: base[j+1:]}
	}
	return Name{Pname: base}
}

// Packages lists the closure's distinct name/version pairs, outputs
// folded together, sorted. Paths without a version (config files, units)
// are left out: nothing can be matched on them.
func (c Closure) Packages() []Name {
	seen := map[Name]bool{}
	var out []Name
	for base := range c {
		n := ParseName(base)
		n.Output = ""
		if n.Version == "" || seen[n] {
			continue
		}
		seen[n] = true
		out = append(out, n)
	}
	out = slices.DeleteFunc(out, func(n Name) bool { return covered(n, seen) })
	slices.SortFunc(out, func(a, b Name) int {
		return cmp.Or(strings.Compare(a.Pname, b.Pname), strings.Compare(a.Version, b.Version))
	})
	return out
}

// covered reports whether n is a stand-in for another version of the same
// package in the closure, so a CVE scan doesn't count it twice or match
// it wrongly: a wrapper like glibc "2.44-79-getent" or perl "5.42.3-env"
// next to the real 2.44-79 / 5.42.3, or a config directory like "dbus-1"
// (NixOS's /etc/dbus-1) next to dbus 1.16.2.
func covered(n Name, all map[Name]bool) bool {
	if i := strings.LastIndexByte(n.Version, '-'); i > 0 && isWord(n.Version[i+1:]) {
		if all[Name{Pname: n.Pname, Version: n.Version[:i]}] {
			return true
		}
	}
	if isDigits(n.Version) {
		for other := range all {
			if other.Pname == n.Pname && strings.HasPrefix(other.Version, n.Version+".") {
				return true
			}
		}
	}
	return false
}

func isWord(s string) bool {
	return s != "" && strings.IndexFunc(s, func(r rune) bool { return !unicode.IsLetter(r) }) < 0
}

func isDigits(s string) bool {
	return s != "" && strings.IndexFunc(s, func(r rune) bool { return r < '0' || r > '9' }) < 0
}

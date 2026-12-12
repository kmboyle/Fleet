package store

import (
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

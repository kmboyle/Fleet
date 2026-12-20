// Package nixos reads a NixOS host's system generations and what it is
// running and booted.
package nixos

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/kmboyle/fleet/internal/store"
)

// Paths says where to look. Tests point these at a fake profile tree.
type Paths struct {
	Profiles string // holds system and system-<n>-link
	Running  string
	Booted   string
	Uptime   string
}

var Default = Paths{
	Profiles: "/nix/var/nix/profiles",
	Running:  "/run/current-system",
	Booted:   "/run/booted-system",
	Uptime:   "/proc/uptime",
}

// System is one NixOS system closure.
type System struct {
	Path         string `json:"path"`
	NixosVersion string `json:"nixosVersion,omitempty"`
	// NixpkgsRev is the short nixpkgs revision ending the NixOS version
	// ("26.11.20261023.3ec6363").
	NixpkgsRev string `json:"nixpkgsRev,omitempty"`
	Kernel     string `json:"kernel,omitempty"`
	// ConfigRev is the configuration's git revision
	// (system.configurationRevision), when the configuration sets it.
	ConfigRev string `json:"configRev,omitempty"`
	// ConfigDirty says the configuration was built from a dirty tree:
	// ConfigRev is then the commit the changes sit on, or empty.
	ConfigDirty bool `json:"configDirty,omitempty"`
	// ConfigRevCount is the configuration commit's number on its branch
	// (git rev-list --count), and ConfigCommitted its time in unix
	// seconds, from the module's /etc/fleet/config.json; 0 when the
	// system has none.
	ConfigRevCount  int   `json:"configRevCount,omitempty"`
	ConfigCommitted int64 `json:"configCommitted,omitempty"`
}

type Generation struct {
	Number  int   `json:"number"`
	Created int64 `json:"created"` // unix seconds
	System
	Current bool `json:"current"` // the profile's default: what boots next
	Running bool `json:"running"`
	Booted  bool `json:"booted"`
}

type Host struct {
	Hostname  string `json:"hostname"`
	UptimeSec int64  `json:"uptimeSec"`
	Running   System `json:"running"`
	Booted    System `json:"booted"`
	// BootedGeneration is nil when the booted system's generation has
	// been deleted.
	BootedGeneration *int         `json:"bootedGeneration"`
	Generations      []Generation `json:"generations"` // oldest first
}

var genLink = regexp.MustCompile(`^system-(\d+)-link$`)

func Read(p Paths) (*Host, error) {
	h := &Host{Generations: []Generation{}}
	var err error
	if h.Hostname, err = os.Hostname(); err != nil {
		return nil, err
	}
	if h.Running, err = ReadSystem(p.Running); err != nil {
		return nil, err
	}
	// A container or a chroot may have no booted system.
	h.Booted, _ = ReadSystem(p.Booted)
	h.UptimeSec = readUptime(p.Uptime)

	current, _ := filepath.EvalSymlinks(filepath.Join(p.Profiles, "system"))
	entries, err := os.ReadDir(p.Profiles)
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		m := genLink.FindStringSubmatch(e.Name())
		if m == nil {
			continue
		}
		link := filepath.Join(p.Profiles, e.Name())
		sys, err := ReadSystem(link)
		if err != nil {
			continue // a dangling link: its system was collected
		}
		info, err := os.Lstat(link) // the link's own time is when it was built
		if err != nil {
			return nil, err
		}
		n, _ := strconv.Atoi(m[1])
		g := Generation{
			Number:  n,
			Created: info.ModTime().Unix(),
			System:  sys,
			Current: sys.Path == current,
			Running: sys.Path == h.Running.Path,
			Booted:  sys.Path == h.Booted.Path,
		}
		if g.Booted {
			h.BootedGeneration = &g.Number
		}
		h.Generations = append(h.Generations, g)
	}
	slices.SortFunc(h.Generations, func(a, b Generation) int { return cmp.Compare(a.Number, b.Number) })
	return h, nil
}

// ReadSystem resolves a link like /run/current-system to its store path
// and reads what the system says about itself.
func ReadSystem(link string) (System, error) {
	path, err := filepath.EvalSymlinks(link)
	if err != nil {
		return System{}, err
	}
	s := System{Path: path}
	if v, err := os.ReadFile(filepath.Join(path, "nixos-version")); err == nil {
		s.NixosVersion = strings.TrimSpace(string(v))
		if i := strings.LastIndexByte(s.NixosVersion, '.'); i >= 0 {
			s.NixpkgsRev = s.NixosVersion[i+1:]
		}
	}
	if b, err := os.ReadFile(filepath.Join(path, "sw/bin/nixos-version")); err == nil {
		s.ConfigRev, s.ConfigDirty = parseConfigRev(b)
	}
	if b, err := os.ReadFile(filepath.Join(path, "etc/fleet/config.json")); err == nil {
		var c struct {
			RevCount     int   `json:"revCount"`
			LastModified int64 `json:"lastModified"`
		}
		if json.Unmarshal(b, &c) == nil {
			s.ConfigRevCount, s.ConfigCommitted = c.RevCount, c.LastModified
		}
	}
	// kernel -> /nix/store/<hash>-linux-6.18.58/bzImage
	if k, err := os.Readlink(filepath.Join(path, "kernel")); err == nil {
		s.Kernel = store.ParseName(filepath.Base(filepath.Dir(k))).Version
	}
	return s, nil
}

// parseConfigRev reads configurationRevision from the JSON that a
// system's nixos-version script prints for --json, without running it.
// The NixOS module sets it to self.rev, self.dirtyRev ("<rev>-dirty") or
// "dirty".
func parseConfigRev(script []byte) (rev string, dirty bool) {
	_, rest, ok := bytes.Cut(script, []byte("cat <<'EOF'\n"))
	if !ok {
		return "", false
	}
	doc, _, ok := bytes.Cut(rest, []byte("\nEOF"))
	if !ok {
		return "", false
	}
	var v struct {
		ConfigurationRevision string `json:"configurationRevision"`
	}
	if json.Unmarshal(doc, &v) != nil {
		return "", false
	}
	rev = v.ConfigurationRevision
	if rev == "dirty" {
		return "", true
	}
	if r, ok := strings.CutSuffix(rev, "-dirty"); ok {
		return r, true
	}
	return rev, false
}

func readUptime(path string) int64 {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	var up float64
	fmt.Sscan(string(data), &up)
	return int64(up)
}

// Resolve turns a selector into a store path: a generation number,
// "running", or "booted".
func (h *Host) Resolve(sel string) (string, error) {
	switch sel {
	case "running":
		return h.Running.Path, nil
	case "booted":
		if h.Booted.Path == "" {
			return "", fmt.Errorf("no booted system")
		}
		return h.Booted.Path, nil
	}
	n, err := strconv.Atoi(sel)
	if err != nil {
		return "", fmt.Errorf("bad generation %q", sel)
	}
	for _, g := range h.Generations {
		if g.Number == n {
			return g.Path, nil
		}
	}
	return "", fmt.Errorf("no generation %d", n)
}

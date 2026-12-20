// Package deploy reads the systems a host built from its configuration's
// git revisions (the module's fleet-build@ service), ready for
// fleet-deploy@ to switch to.
//
// For each build, the build directory holds:
//
//	<rev>           out-link to the system (also its GC root)
//	<rev>.activate  what `switch-to-configuration dry-activate` said
//	<rev>.json      `nix flake metadata --json` of the revision, written
//	                last: a build without it isn't finished
package deploy

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/kmboyle/fleet/internal/nixos"
)

var revRE = regexp.MustCompile(`^[0-9a-f]{40}$`)

// ValidRev says whether s is a full git revision, the only thing the
// units take besides "head".
func ValidRev(s string) bool { return revRE.MatchString(s) }

// BuildUnit builds a revision, or the configuration's head for "head".
func BuildUnit(ref string) string { return "fleet-build@" + ref + ".service" }

// DeployUnit switches to a revision's build.
func DeployUnit(rev string) string { return "fleet-deploy@" + rev + ".service" }

// Unit says whether unit is one of the deploy units, with a valid instance.
func Unit(unit string) bool {
	if ref, ok := strings.CutPrefix(unit, "fleet-build@"); ok {
		ref, ok = strings.CutSuffix(ref, ".service")
		return ok && (ref == "head" || ValidRev(ref))
	}
	if rev, ok := strings.CutPrefix(unit, "fleet-deploy@"); ok {
		rev, ok = strings.CutSuffix(rev, ".service")
		return ok && ValidRev(rev)
	}
	return false
}

type Build struct {
	Rev string `json:"rev"`
	// LastModified is the commit's time, in unix seconds.
	LastModified int64 `json:"lastModified,omitempty"`
	// RevCount is the commit's number on its branch (git rev-list
	// --count); 0 when the flake's type doesn't say (github:).
	RevCount int    `json:"revCount,omitempty"`
	URL      string `json:"url,omitempty"`
	// Built is when the build finished, in unix seconds.
	Built int64 `json:"built"`
	nixos.System
	Activation Activation `json:"activation"`
}

// Activation is what switching to the build would do to units, by verb
// ("stop", "restart", "reload", "start", "NOT stop"), and the dry run's
// full output.
type Activation struct {
	Units map[string][]string `json:"units"`
	Text  string              `json:"text"`
	// User is the NixOS-wide user units (etc/systemd/user) that differ
	// from the running system's, by "changed", "added" and "removed".
	// dry-activate covers system units only, and a switch reloads user
	// managers without restarting their units.
	User map[string][]string `json:"user,omitempty"`
}

// Running is the system a build's user units are compared against.
var Running = nixos.Default.Running

// switch-to-configuration's dry-activate lines: "would restart the
// following units: a.service, b.service".
var wouldRE = regexp.MustCompile(`^would (.+?) the following (?:changed )?units: (.*)$`)

func ParseActivation(text string) Activation {
	a := Activation{Units: map[string][]string{}, Text: text}
	for line := range strings.Lines(text) {
		m := wouldRE.FindStringSubmatch(strings.TrimSpace(line))
		if m == nil {
			continue
		}
		for u := range strings.SplitSeq(m[2], ",") {
			if u = strings.TrimSpace(u); u != "" {
				a.Units[m[1]] = append(a.Units[m[1]], u)
			}
		}
	}
	return a
}

// List returns the finished builds in dir, newest first. A missing dir
// has none.
func List(dir string) ([]Build, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return []Build{}, nil
	}
	if err != nil {
		return nil, err
	}
	builds := []Build{}
	for _, e := range entries {
		rev, ok := strings.CutSuffix(e.Name(), ".json")
		if !ok || !ValidRev(rev) {
			continue
		}
		b, err := Get(dir, rev)
		if errors.Is(err, fs.ErrNotExist) {
			continue // collected, or pruned under us
		}
		if err != nil {
			return nil, err
		}
		builds = append(builds, b)
	}
	slices.SortFunc(builds, func(a, b Build) int { return cmp.Compare(b.Built, a.Built) })
	return builds, nil
}

// Get reads one finished build. An unfinished or missing one is
// fs.ErrNotExist.
func Get(dir, rev string) (Build, error) {
	if !ValidRev(rev) {
		return Build{}, fmt.Errorf("bad revision %q", rev)
	}
	base := filepath.Join(dir, rev)
	meta, err := os.ReadFile(base + ".json")
	if err != nil {
		return Build{}, err
	}
	b := Build{Rev: rev}
	if err := json.Unmarshal(meta, &struct {
		LastModified *int64  `json:"lastModified"`
		RevCount     *int    `json:"revCount"`
		URL          *string `json:"url"`
	}{&b.LastModified, &b.RevCount, &b.URL}); err != nil {
		return Build{}, fmt.Errorf("%s.json: %w", base, err)
	}
	if b.System, err = nixos.ReadSystem(base); err != nil {
		return Build{}, err
	}
	info, err := os.Stat(base + ".json")
	if err != nil {
		return Build{}, err
	}
	b.Built = info.ModTime().Unix()
	text, err := os.ReadFile(base + ".activate")
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return Build{}, err
	}
	b.Activation = ParseActivation(string(text))
	if b.Activation.User, err = UserUnits(Running, base); err != nil {
		return Build{}, err
	}
	return b, nil
}

// UserUnits compares two systems' etc/systemd/user. A unit's drop-ins
// (<unit>.d) count as the unit; .wants/.requires links are left out,
// since the units they point at show up themselves.
func UserUnits(from, to string) (map[string][]string, error) {
	a, err := userUnitFiles(from)
	if err != nil {
		return nil, err
	}
	b, err := userUnitFiles(to)
	if err != nil {
		return nil, err
	}
	out := map[string][]string{}
	for u, f := range b {
		g, ok := a[u]
		switch {
		case !ok:
			out["added"] = append(out["added"], u)
		case !maps.Equal(f, g):
			out["changed"] = append(out["changed"], u)
		}
	}
	for u := range a {
		if _, ok := b[u]; !ok {
			out["removed"] = append(out["removed"], u)
		}
	}
	for _, l := range out {
		slices.Sort(l)
	}
	return out, nil
}

// userUnitFiles maps each unit in system/etc/systemd/user to its files
// (relative path → resolved store path). A system without the directory
// has no user units.
func userUnitFiles(system string) (map[string]map[string]string, error) {
	root, err := filepath.EvalSymlinks(filepath.Join(system, "etc/systemd/user"))
	if errors.Is(err, fs.ErrNotExist) {
		return map[string]map[string]string{}, nil
	}
	if err != nil {
		return nil, err
	}
	units := map[string]map[string]string{}
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		top, _, _ := strings.Cut(rel, string(filepath.Separator))
		if strings.HasSuffix(top, ".wants") || strings.HasSuffix(top, ".requires") {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		target, err := filepath.EvalSymlinks(path)
		if errors.Is(err, fs.ErrNotExist) {
			target = "(dangling)"
		} else if err != nil {
			return err
		}
		unit := strings.TrimSuffix(top, ".d")
		if units[unit] == nil {
			units[unit] = map[string]string{}
		}
		units[unit][rel] = target
		return nil
	})
	return units, err
}

// Package diff compares two system closures package by package, like nvd.
package diff

import (
	"cmp"
	"slices"
	"strings"

	"github.com/kmboyle/fleet/internal/store"
)

// Change is one package that differs between closures. Versions are sorted
// and deduplicated; a package can be in a closure at several versions.
type Change struct {
	Pname     string   `json:"pname"`
	From      []string `json:"from,omitempty"`
	To        []string `json:"to,omitempty"`
	SizeDelta int64    `json:"sizeDelta"`
}

type Diff struct {
	SizeFrom  int64    `json:"sizeFrom"`
	SizeTo    int64    `json:"sizeTo"`
	PathsFrom int      `json:"pathsFrom"`
	PathsTo   int      `json:"pathsTo"`
	Added     []Change `json:"added"`
	Removed   []Change `json:"removed"`
	Updated   []Change `json:"updated"`
	// Rebuilt counts paths whose name and version stayed the same but
	// whose hash changed: a dependency or build flag moved underneath.
	Rebuilt int `json:"rebuilt"`
}

type pkg struct {
	versions map[string]bool
	size     int64
}

func group(c store.Closure) map[string]*pkg {
	out := map[string]*pkg{}
	for base, info := range c {
		n := store.ParseName(base)
		p, ok := out[n.Pname]
		if !ok {
			p = &pkg{versions: map[string]bool{}}
			out[n.Pname] = p
		}
		p.versions[n.Version] = true
		p.size += info.NarSize
	}
	return out
}

func versions(p *pkg) []string {
	if p == nil {
		return nil
	}
	var vs []string
	for v := range p.versions {
		if v != "" {
			vs = append(vs, v)
		}
	}
	slices.Sort(vs)
	return vs
}

func Compute(from, to store.Closure) Diff {
	d := Diff{
		SizeFrom:  from.Size(),
		SizeTo:    to.Size(),
		PathsFrom: len(from),
		PathsTo:   len(to),
		Added:     []Change{},
		Removed:   []Change{},
		Updated:   []Change{},
	}
	a, b := group(from), group(to)
	for name, pb := range b {
		pa := a[name]
		if pa == nil {
			d.Added = append(d.Added, Change{Pname: name, To: versions(pb), SizeDelta: pb.size})
			continue
		}
		va, vb := versions(pa), versions(pb)
		if !slices.Equal(va, vb) {
			d.Updated = append(d.Updated, Change{Pname: name, From: va, To: vb, SizeDelta: pb.size - pa.size})
		}
	}
	for name, pa := range a {
		if b[name] == nil {
			d.Removed = append(d.Removed, Change{Pname: name, From: versions(pa), SizeDelta: -pa.size})
		}
	}

	// A new hash under an unchanged name is a rebuild.
	seen := map[string]bool{}
	for base := range from {
		seen[base[min(33, len(base)):]] = true
	}
	for base := range to {
		if _, ok := from[base]; !ok && seen[base[min(33, len(base)):]] {
			d.Rebuilt++
		}
	}

	bySize := func(x, y Change) int {
		return cmp.Or(cmp.Compare(abs(y.SizeDelta), abs(x.SizeDelta)), strings.Compare(x.Pname, y.Pname))
	}
	slices.SortFunc(d.Added, bySize)
	slices.SortFunc(d.Removed, bySize)
	slices.SortFunc(d.Updated, bySize)
	return d
}

func abs(n int64) int64 {
	if n < 0 {
		return -n
	}
	return n
}

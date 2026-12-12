package diff

import (
	"slices"
	"testing"

	"github.com/kmboyle/fleet/internal/store"
)

// hash pads a fake hash to the 32 characters store names have.
func hash(c byte) string {
	b := make([]byte, 32)
	for i := range b {
		b[i] = c
	}
	return string(b)
}

func TestCompute(t *testing.T) {
	from := store.Closure{
		hash('a') + "-firefox-157.0": {NarSize: 100},
		hash('b') + "-glibc-2.44":    {NarSize: 50},
		hash('c') + "-oldtool-1.0":   {NarSize: 7},
		hash('d') + "-etc":           {NarSize: 1},
	}
	to := store.Closure{
		hash('e') + "-firefox-158.0": {NarSize: 130},
		hash('f') + "-glibc-2.44":    {NarSize: 50}, // same version, new hash
		hash('g') + "-newtool-2.0":   {NarSize: 9},
		hash('h') + "-etc":           {NarSize: 2}, // unversioned: never "updated"
	}
	d := Compute(from, to)

	if d.SizeFrom != 158 || d.SizeTo != 191 {
		t.Errorf("sizes %d -> %d", d.SizeFrom, d.SizeTo)
	}
	if len(d.Updated) != 1 || d.Updated[0].Pname != "firefox" ||
		!slices.Equal(d.Updated[0].From, []string{"157.0"}) || !slices.Equal(d.Updated[0].To, []string{"158.0"}) ||
		d.Updated[0].SizeDelta != 30 {
		t.Errorf("updated = %+v", d.Updated)
	}
	if len(d.Added) != 1 || d.Added[0].Pname != "newtool" || d.Added[0].SizeDelta != 9 {
		t.Errorf("added = %+v", d.Added)
	}
	if len(d.Removed) != 1 || d.Removed[0].Pname != "oldtool" || d.Removed[0].SizeDelta != -7 {
		t.Errorf("removed = %+v", d.Removed)
	}
	if d.Rebuilt != 2 { // glibc and etc
		t.Errorf("rebuilt = %d, want 2", d.Rebuilt)
	}
}

package hub

import (
	"slices"
	"strings"
	"time"

	"github.com/kmboyle/fleet/internal/flakelock"
	"github.com/kmboyle/fleet/internal/upgrade"
)

// Fleet is the overview /api/fleet serves.
type Fleet struct {
	Hosts []Host `json:"hosts"`
	// Newest is the newest nixpkgs running anywhere in the fleet.
	Newest *Nixpkgs `json:"newest"`
	// Lock is the nixpkgs in the hub's reference flake.lock (the
	// configuration's main branch); nil without one.
	Lock *Nixpkgs `json:"lock"`
}

// Nixpkgs is one nixpkgs revision. Hosts only report the short rev and its
// commit date from nixos-version, so revisions are compared by date.
type Nixpkgs struct {
	Rev  string `json:"rev"`
	Date string `json:"date"`           // YYYY-MM-DD, UTC
	Host string `json:"host,omitempty"` // for Newest: who runs it
}

type Host struct {
	Name      string `json:"name"`
	Reachable bool   `json:"reachable"`
	LastSeen  int64  `json:"lastSeen,omitempty"` // unix seconds; 0: never
	Error     string `json:"error,omitempty"`

	// The rest is from the last good poll, however old.
	Hostname     string `json:"hostname,omitempty"`
	NixosVersion string `json:"nixosVersion,omitempty"`
	Kernel       string `json:"kernel,omitempty"`
	UptimeSec    int64  `json:"uptimeSec,omitempty"`
	// ConfigRev is the configuration commit the running system was built
	// from, and ConfigDirty whether the tree had uncommitted changes.
	ConfigRev   string `json:"configRev,omitempty"`
	ConfigDirty bool   `json:"configDirty,omitempty"`
	// Generation is the running generation; 0 when it isn't one (a
	// `nixos-rebuild test`) or is unknown.
	Generation        int   `json:"generation,omitempty"`
	GenerationCreated int64 `json:"generationCreated,omitempty"`
	Generations       int   `json:"generations"`

	Nixpkgs *Nixpkgs `json:"nixpkgs,omitempty"`
	// Locked is the nixpkgs in the flake.lock the host was built from.
	// Hosts that upgrade themselves with --update-input run ahead of it.
	Locked *Nixpkgs `json:"locked,omitempty"`

	// RebootPending: the running system isn't the one it booted, and
	// KernelChanged says whether that matters for the kernel.
	RebootPending bool `json:"rebootPending"`
	KernelChanged bool `json:"kernelChanged"`

	Upgrade *upgrade.Status `json:"upgrade,omitempty"`

	// Behind lists what the host's nixpkgs is older than: "fleet" (the
	// newest running elsewhere) and/or "lock" (the reference lock).
	Behind []string `json:"behind"`
}

// Summarize builds the overview from snapshots, in target order. lock is
// the reference flake.lock's inputs, or nil.
func Summarize(targets []Target, snaps map[string]Snapshot, lock []flakelock.Input) Fleet {
	f := Fleet{Hosts: []Host{}, Lock: lockedNixpkgs(lock)}
	for _, t := range targets {
		s := snaps[t.Name]
		h := Host{Name: t.Name, Reachable: s.Err == "" && s.Host != nil, Error: s.Err, Behind: []string{}}
		if !s.LastSeen.IsZero() {
			h.LastSeen = s.LastSeen.Unix()
		}
		if s.Host != nil {
			fillHost(&h, s)
		}
		f.Hosts = append(f.Hosts, h)
	}

	for _, h := range f.Hosts {
		if h.Nixpkgs != nil && (f.Newest == nil || h.Nixpkgs.Date > f.Newest.Date) {
			f.Newest = &Nixpkgs{Rev: h.Nixpkgs.Rev, Date: h.Nixpkgs.Date, Host: h.Name}
		}
	}
	for i := range f.Hosts {
		h := &f.Hosts[i]
		if h.Nixpkgs == nil {
			continue
		}
		if f.Newest != nil && h.Nixpkgs.Date < f.Newest.Date {
			h.Behind = append(h.Behind, "fleet")
		}
		if f.Lock != nil && h.Nixpkgs.Date < f.Lock.Date {
			h.Behind = append(h.Behind, "lock")
		}
	}
	return f
}

func fillHost(h *Host, s Snapshot) {
	n := s.Host
	h.Hostname = n.Hostname
	h.NixosVersion = n.Running.NixosVersion
	h.Kernel = n.Running.Kernel
	h.UptimeSec = n.UptimeSec
	h.ConfigRev, h.ConfigDirty = n.Running.ConfigRev, n.Running.ConfigDirty
	h.Generations = len(n.Generations)
	for _, g := range n.Generations {
		if g.Running {
			h.Generation, h.GenerationCreated = g.Number, g.Created
		}
	}
	h.Nixpkgs = runningNixpkgs(n.Running.NixosVersion)
	h.Locked = lockedNixpkgs(s.Inputs)
	if n.Booted.Path != "" && n.Booted.Path != n.Running.Path {
		h.RebootPending = true
		h.KernelChanged = n.Booted.Kernel != n.Running.Kernel
	}
	h.Upgrade = s.Upgrade
}

// runningNixpkgs reads "26.11.20261023.3ec6363": the version suffix is
// nixpkgs' commit date and short rev. Nil when the version has no such
// suffix (a nixpkgs checkout without git info).
func runningNixpkgs(version string) *Nixpkgs {
	parts := strings.Split(version, ".")
	if len(parts) < 2 {
		return nil
	}
	date, rev := parts[len(parts)-2], parts[len(parts)-1]
	t, err := time.Parse("20060102", date)
	if err != nil || rev == "" {
		return nil
	}
	return &Nixpkgs{Rev: rev, Date: t.Format(time.DateOnly)}
}

// lockedNixpkgs finds the root's nixpkgs input in a parsed flake.lock.
func lockedNixpkgs(inputs []flakelock.Input) *Nixpkgs {
	i := slices.IndexFunc(inputs, func(in flakelock.Input) bool { return in.Name == "nixpkgs" })
	if i < 0 || inputs[i].Rev == "" {
		return nil
	}
	in := inputs[i]
	return &Nixpkgs{
		Rev:  in.Rev[:min(7, len(in.Rev))],
		Date: time.Unix(in.LastModified, 0).UTC().Format(time.DateOnly),
	}
}

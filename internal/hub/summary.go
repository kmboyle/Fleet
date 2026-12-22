package hub

import (
	"slices"
	"strings"
	"time"

	"github.com/kmboyle/fleet/internal/flakelock"
	"github.com/kmboyle/fleet/internal/health"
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
	// Config is the newest configuration commit built or running
	// anywhere in the fleet: what hosts' ConfigBehind counts from. Nil
	// until some system records its commit number.
	Config *ConfigCommit `json:"config"`
}

// ConfigCommit is one configuration commit, numbered by its place on the
// branch (git rev-list --count): on a linear branch the difference of two
// numbers is the commits between them.
type ConfigCommit struct {
	Rev       string `json:"rev"`
	RevCount  int    `json:"revCount"`
	Committed int64  `json:"committed,omitempty"` // unix seconds
	Host      string `json:"host"`                // who built or runs it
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
	// ConfigBehind is how many commits the running configuration is
	// behind the fleet's newest (Fleet.Config); nil when either commit's
	// number is unknown.
	ConfigBehind *int `json:"configBehind,omitempty"`
	// ConfigCommitted is the running configuration commit's time, in
	// unix seconds; 0 when unknown.
	ConfigCommitted int64 `json:"configCommitted,omitempty"`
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

	// Health is the host's failed and watched units, as of the last poll
	// that got them; nil when its agent doesn't report them.
	Health *health.Health `json:"health,omitempty"`

	// Behind lists what the host's nixpkgs is older than: "fleet" (the
	// newest running elsewhere) and/or "lock" (the reference lock).
	Behind []string `json:"behind"`

	configRevCount int // the running configuration's number; 0: unknown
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
	configBehind(&f, targets, snaps)
	return f
}

// configBehind finds the fleet's newest configuration commit and counts
// each host's commits behind it. Commit numbers come from the systems
// themselves (the module's configFlake) and from hosts' builds, which
// also number systems deployed by hand before either existed.
func configBehind(f *Fleet, targets []Target, snaps map[string]Snapshot) {
	counts := map[string]int{} // rev -> number
	consider := func(rev string, n int, committed int64, host string) {
		if rev == "" || n <= 0 {
			return
		}
		counts[rev] = n
		if f.Config == nil || n > f.Config.RevCount {
			f.Config = &ConfigCommit{Rev: rev, RevCount: n, Committed: committed, Host: host}
		}
	}
	for _, t := range targets {
		s := snaps[t.Name]
		for _, b := range s.Builds {
			consider(b.Rev, b.RevCount, b.LastModified, t.Name)
		}
	}
	for i := range f.Hosts {
		h := &f.Hosts[i]
		consider(h.ConfigRev, h.configRevCount, h.ConfigCommitted, h.Name)
	}
	if f.Config == nil {
		return
	}
	for i := range f.Hosts {
		h := &f.Hosts[i]
		n := h.configRevCount
		if n == 0 {
			n = counts[h.ConfigRev]
		}
		if n == 0 {
			continue
		}
		behind := max(f.Config.RevCount-n, 0)
		h.ConfigBehind = &behind
	}
}

func fillHost(h *Host, s Snapshot) {
	n := s.Host
	h.Hostname = n.Hostname
	h.NixosVersion = n.Running.NixosVersion
	h.Kernel = n.Running.Kernel
	h.UptimeSec = n.UptimeSec
	h.ConfigRev, h.ConfigDirty = n.Running.ConfigRev, n.Running.ConfigDirty
	h.ConfigCommitted, h.configRevCount = n.Running.ConfigCommitted, n.Running.ConfigRevCount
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
	h.Health = s.Health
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

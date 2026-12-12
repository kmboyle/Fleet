// Package store reads closures from the Nix store and makes sense of store
// path names.
package store

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
)

// PathInfo is one store path in a closure.
type PathInfo struct {
	NarSize    int64    `json:"narSize"`
	References []string `json:"references"` // base names
}

// Closure maps base names ("<hash>-firefox-158.0.1") to path info.
type Closure map[string]PathInfo

// Size is the total NAR size of the closure.
func (c Closure) Size() int64 {
	var n int64
	for _, p := range c {
		n += p.NarSize
	}
	return n
}

// Store reads closures with `nix path-info`, caching each one forever:
// a store path never changes, so neither does its closure.
type Store struct {
	mu    sync.Mutex
	cache map[string]*entry
}

type entry struct {
	once    sync.Once
	closure Closure
	err     error
}

func New() *Store { return &Store{cache: map[string]*entry{}} }

// Closure returns the closure of a store path. Concurrent calls for the
// same path share one `nix path-info` run.
func (s *Store) Closure(ctx context.Context, path string) (Closure, error) {
	s.mu.Lock()
	e, ok := s.cache[path]
	if !ok {
		e = &entry{}
		s.cache[path] = e
	}
	s.mu.Unlock()

	e.once.Do(func() { e.closure, e.err = pathInfo(ctx, path) })
	if e.err != nil {
		// Don't cache failures (a cancelled request, say).
		s.mu.Lock()
		delete(s.cache, path)
		s.mu.Unlock()
	}
	return e.closure, e.err
}

func pathInfo(ctx context.Context, path string) (Closure, error) {
	// --json-format 2 is the current format; Nix before 2.33 doesn't know
	// the flag and only speaks format 1.
	out, err := run(ctx, "nix", "path-info", "--recursive", "--json", "--json-format", "2", path)
	if err != nil && strings.Contains(err.Error(), "json-format") {
		out, err = run(ctx, "nix", "path-info", "--recursive", "--json", path)
	}
	if err != nil {
		return nil, err
	}
	return decode(out)
}

func run(ctx context.Context, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("%s %s: %w: %s", name, strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return out, nil
}

// decode reads either JSON format, keying everything by base name.
//
//	format 1: {"/nix/store/<name>": {...}}
//	format 2: {"version": 2, "storeDir": "/nix/store", "info": {"<name>": {...}}}
func decode(data []byte) (Closure, error) {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(data, &top); err != nil {
		return nil, fmt.Errorf("nix path-info output: %w", err)
	}
	if info, ok := top["info"]; ok {
		// A fresh map: unmarshalling into top would keep "version" and
		// "storeDir" alongside the paths.
		top = nil
		if err := json.Unmarshal(info, &top); err != nil {
			return nil, fmt.Errorf("nix path-info output: %w", err)
		}
	}
	c := make(Closure, len(top))
	for path, raw := range top {
		var p PathInfo
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, fmt.Errorf("nix path-info output for %s: %w", path, err)
		}
		for i, r := range p.References {
			p.References[i] = filepath.Base(r)
		}
		c[filepath.Base(path)] = p
	}
	return c, nil
}

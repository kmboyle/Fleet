// Package flakelock reads a flake.lock and reports its direct inputs.
package flakelock

import (
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"
)

type Input struct {
	Name         string `json:"name"`
	Type         string `json:"type,omitempty"`
	Source       string `json:"source,omitempty"` // owner/repo, or a URL
	Ref          string `json:"ref,omitempty"`    // the branch or tag asked for
	Rev          string `json:"rev,omitempty"`
	LastModified int64  `json:"lastModified,omitempty"` // unix seconds
	// Follows is set when the input follows another ("home-manager/nixpkgs")
	// instead of being locked itself.
	Follows string `json:"follows,omitempty"`
}

type lockFile struct {
	Root  string          `json:"root"`
	Nodes map[string]node `json:"nodes"`
}

type node struct {
	// Each value is a node key, or a follows path as a list of input names.
	Inputs   map[string]json.RawMessage `json:"inputs"`
	Locked   *ref                       `json:"locked"`
	Original *ref                       `json:"original"`
}

type ref struct {
	Type         string `json:"type"`
	Owner        string `json:"owner"`
	Repo         string `json:"repo"`
	URL          string `json:"url"`
	Ref          string `json:"ref"`
	Rev          string `json:"rev"`
	LastModified int64  `json:"lastModified"`
}

// Parse returns the root's direct inputs, sorted by name. Inputs map to
// lock nodes by key, which need not match the name: the root's "nixpkgs"
// is often a node like "nixpkgs_7".
func Parse(r io.Reader) ([]Input, error) {
	var lock lockFile
	if err := json.NewDecoder(r).Decode(&lock); err != nil {
		return nil, fmt.Errorf("flake.lock: %w", err)
	}
	root, ok := lock.Nodes[lock.Root]
	if !ok {
		return nil, fmt.Errorf("flake.lock: no root node %q", lock.Root)
	}
	inputs := []Input{}
	for name, raw := range root.Inputs {
		in := Input{Name: name}
		var key string
		var follows []string
		if json.Unmarshal(raw, &key) != nil {
			if err := json.Unmarshal(raw, &follows); err != nil {
				return nil, fmt.Errorf("flake.lock: input %s: %w", name, err)
			}
			in.Follows = strings.Join(follows, "/")
			inputs = append(inputs, in)
			continue
		}
		n := lock.Nodes[key]
		if l := n.Locked; l != nil {
			in.Type = l.Type
			in.Rev = l.Rev
			in.LastModified = l.LastModified
			in.Source = l.URL
			if l.Owner != "" {
				in.Source = l.Owner + "/" + l.Repo
			}
		}
		if n.Original != nil {
			in.Ref = n.Original.Ref
		}
		inputs = append(inputs, in)
	}
	slices.SortFunc(inputs, func(a, b Input) int { return strings.Compare(a.Name, b.Name) })
	return inputs, nil
}

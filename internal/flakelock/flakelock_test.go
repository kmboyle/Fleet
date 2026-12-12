package flakelock

import (
	"strings"
	"testing"
)

const lock = `{
  "version": 7,
  "root": "root",
  "nodes": {
    "root": {"inputs": {"nixpkgs": "nixpkgs_7", "home-manager": "home-manager", "hm-nixpkgs": ["home-manager", "nixpkgs"]}},
    "nixpkgs": {"locked": {"type": "github", "owner": "someone", "repo": "else", "rev": "wrong", "lastModified": 1}},
    "nixpkgs_7": {
      "locked": {"type": "github", "owner": "nixos", "repo": "nixpkgs", "rev": "3ec636362e18", "lastModified": 1792700000},
      "original": {"type": "github", "owner": "nixos", "repo": "nixpkgs", "ref": "nixos-unstable"}
    },
    "home-manager": {"locked": {"type": "git", "url": "https://example.com/hm.git", "rev": "abc", "lastModified": 1790000000}}
  }
}`

func TestParse(t *testing.T) {
	in, err := Parse(strings.NewReader(lock))
	if err != nil {
		t.Fatal(err)
	}
	if len(in) != 3 {
		t.Fatalf("got %d inputs: %+v", len(in), in)
	}
	// Sorted: hm-nixpkgs, home-manager, nixpkgs.
	if in[0].Name != "hm-nixpkgs" || in[0].Follows != "home-manager/nixpkgs" {
		t.Errorf("follows input = %+v", in[0])
	}
	if in[1].Source != "https://example.com/hm.git" {
		t.Errorf("git input = %+v", in[1])
	}
	want := Input{Name: "nixpkgs", Type: "github", Source: "nixos/nixpkgs", Ref: "nixos-unstable", Rev: "3ec636362e18", LastModified: 1792700000}
	if in[2] != want {
		t.Errorf("nixpkgs = %+v, want the root's node nixpkgs_7: %+v", in[2], want)
	}
}

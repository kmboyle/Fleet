package main

import (
	"strings"
	"testing"

	"github.com/kmboyle/fleet/internal/action"
)

func TestKnown(t *testing.T) {
	a := &agent{actions: map[string]action.Action{"upgrade": {Unit: "nixos-upgrade.service"}}}
	// Rollback and deploy are off: their units are readable anyway.
	for unit, want := range map[string]bool{
		"nixos-upgrade.service":                                true,
		"fleet-build@head.service":                             true,
		"fleet-deploy@" + strings.Repeat("a", 40) + ".service": true,
		"fleet-deploy@head.service":                            false,
		"fleet-switch@3.service":                               true,
		"fleet-switch@142.service":                             true,
		"fleet-switch@-1.service":                              false,
		"fleet-switch@03.service":                              false,
		"fleet-switch@3.service.bak":                           false,
		"fleet-switch@x.service":                               false,
		"sshd.service":                                         false,
	} {
		if got := a.known(unit); got != want {
			t.Errorf("known(%q) = %v, want %v", unit, got, want)
		}
	}
}

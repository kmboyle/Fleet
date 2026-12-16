package main

import (
	"testing"

	"github.com/kmboyle/fleet/internal/action"
)

func TestKnown(t *testing.T) {
	a := &agent{actions: map[string]action.Action{"upgrade": {Unit: "nixos-upgrade.service"}}}
	if !a.known("nixos-upgrade.service") || a.known("sshd.service") || a.known("fleet-switch@3.service") {
		t.Fatal("without rollback: only declared units")
	}
	a.rollback = true
	for unit, want := range map[string]bool{
		"fleet-switch@3.service":     true,
		"fleet-switch@142.service":   true,
		"fleet-switch@-1.service":    false,
		"fleet-switch@03.service":    false,
		"fleet-switch@3.service.bak": false,
		"fleet-switch@x.service":     false,
		"sshd.service":               false,
	} {
		if got := a.known(unit); got != want {
			t.Errorf("known(%q) = %v, want %v", unit, got, want)
		}
	}
}

package health

import (
	"context"
	"slices"
	"strings"
	"testing"
)

const show = `Id=blocky.service
Description=Fast and lightweight DNS proxy as ad-blocker
LoadState=loaded
ActiveState=active
SubState=running
StateChangeTimestamp=@1797771031
Result=success

Id=nope.service
Description=nope.service
LoadState=not-found
ActiveState=inactive
SubState=dead
StateChangeTimestamp=
Result=success

Id=nix-gc.service
Description=Nix Garbage Collector
LoadState=loaded
ActiveState=inactive
SubState=dead
StateChangeTimestamp=@1797829464
Result=success

Id=redis.service
Description=Redis Server
LoadState=loaded
ActiveState=failed
SubState=failed
StateChangeTimestamp=@1797800000
Result=exit-code
`

func TestCheck(t *testing.T) {
	defer func(r func(context.Context, string, ...string) ([]byte, error)) { Run = r }(Run)
	var asked []string
	Run = func(_ context.Context, name string, args ...string) ([]byte, error) {
		if args[0] == "list-units" {
			return []byte(`[{"unit":"redis.service","load":"loaded","active":"failed","sub":"failed","description":"Redis Server"}]`), nil
		}
		asked = args[slices.Index(args, "--")+1:]
		return []byte(show), nil
	}

	h, err := Check(context.Background(), []string{"blocky.service", "nope.service", "nix-gc.service"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(asked, " ") != "blocky.service nope.service nix-gc.service redis.service" {
		t.Errorf("asked for %v", asked)
	}
	if len(h.Watched) != 3 || len(h.Failed) != 1 || h.Failed[0].Unit != "redis.service" || h.Failed[0].Result != "exit-code" {
		t.Fatalf("%+v", h)
	}
	ok := []bool{true, false, true} // running; missing; a oneshot that succeeded
	for i, u := range h.Watched {
		if u.OK() != ok[i] {
			t.Errorf("%s: OK() = %v", u.Unit, u.OK())
		}
	}
	if h.Watched[0].Changed != 1797771031 || h.Watched[1].Changed != 0 {
		t.Errorf("changed: %d, %d", h.Watched[0].Changed, h.Watched[1].Changed)
	}
}

func TestCheckNothing(t *testing.T) {
	defer func(r func(context.Context, string, ...string) ([]byte, error)) { Run = r }(Run)
	Run = func(_ context.Context, name string, args ...string) ([]byte, error) {
		if args[0] != "list-units" {
			t.Errorf("unexpected systemctl %v", args)
		}
		return []byte(`[]`), nil
	}
	h, err := Check(context.Background(), nil)
	if err != nil || h.Failed == nil || h.Watched == nil || len(h.Failed)+len(h.Watched) != 0 {
		t.Fatalf("%+v, %v", h, err)
	}
}

// The real systemctl, if there is one: the flags must be accepted.
func TestCheckLive(t *testing.T) {
	if _, err := Run(context.Background(), "systemctl", "--version"); err != nil {
		t.Skip("no systemctl")
	}
	h, err := Check(context.Background(), []string{"fleet-test-missing.service"})
	if err != nil {
		t.Fatal(err)
	}
	if len(h.Watched) != 1 || h.Watched[0].LoadState != "not-found" || h.Watched[0].OK() {
		t.Errorf("%+v", h.Watched)
	}
}

package store

import "testing"

func TestParseName(t *testing.T) {
	tests := []struct {
		in   string
		want Name
	}{
		{"00fs4zz9c0jjcvs62wg39b91dydz7zqb-libidn2-2.3.8", Name{"libidn2", "2.3.8", ""}},
		{"2lgg8jqyzjp60svh7kmp39kqwnig31p2-util-linux-2.42.4-bin", Name{"util-linux", "2.42.4", "bin"}},
		{"0vr3l0sxz3arj2jlk44wsp0f0m4b4yli-getent-glibc-2.44-57", Name{"getent-glibc", "2.44-57", ""}},
		{"9hx70cj8ja9v07ghlyrmpjhjl75vjr38-python3.14-secretstorage-3.5.0", Name{"python3.14-secretstorage", "3.5.0", ""}},
		{"ajsmcmjq4lcja04n8rscc9iy0p7sfzs4-nixos-system-kbznixhypr-26.11.20261023.3ec6363", Name{"nixos-system-kbznixhypr", "26.11.20261023.3ec6363", ""}},
		{"0ngwsx3g8q8xzc9ydg4fv863asgzb5nk-firmware", Name{"firmware", "", ""}},
		{"0ngwsx3g8q8xzc9ydg4fv863asgzb5nk-unit-dbus.service", Name{"unit-dbus.service", "", ""}},
		{"0ngwsx3g8q8xzc9ydg4fv863asgzb5nk-hello-man", Name{"hello", "", "man"}},
		{"linux-6.18.58", Name{"linux", "6.18.58", ""}}, // no hash
	}
	for _, tt := range tests {
		if got := ParseName(tt.in); got != tt.want {
			t.Errorf("ParseName(%q) = %+v, want %+v", tt.in, got, tt.want)
		}
	}
}

func TestDecodeBothFormats(t *testing.T) {
	v1 := `{"/nix/store/aaa-x-1": {"narSize": 10, "references": ["/nix/store/bbb-y-2"]}, "/nix/store/bbb-y-2": {"narSize": 5, "references": []}}`
	v2 := `{"version": 2, "storeDir": "/nix/store", "info": {"aaa-x-1": {"narSize": 10, "references": ["bbb-y-2"]}, "bbb-y-2": {"narSize": 5, "references": []}}}`
	for name, in := range map[string]string{"v1": v1, "v2": v2} {
		c, err := decode([]byte(in))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(c) != 2 || c.Size() != 15 || c["aaa-x-1"].References[0] != "bbb-y-2" {
			t.Errorf("%s: decoded %+v", name, c)
		}
	}
}

package action

import "testing"

func TestParseRealtime(t *testing.T) {
	for _, c := range []struct {
		in   string
		want int64
	}{
		{`{"__REALTIME_TIMESTAMP":"1797777987123456","MESSAGE":"Finished."}` + "\n", 1797777987},
		{``, 0},
		{`{"MESSAGE":"x"}`, 0},
		{`not json`, 0},
	} {
		if got := parseRealtime([]byte(c.in)); got != c.want {
			t.Errorf("parseRealtime(%q) = %d, want %d", c.in, got, c.want)
		}
	}
}

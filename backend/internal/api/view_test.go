package api

import "testing"

func TestParseRange(t *testing.T) {
	for _, c := range []struct {
		in       string
		off, len int64
		ok       bool
	}{
		{"", 0, 0, false}, {"bytes=0-", 0, 0, true}, {"bytes=5-9", 5, 5, true}, {"bytes=0-0", 0, 1, true},
		{"bytes=-5", 0, 0, false}, {"bytes=9-5", 0, 0, false}, {"bytes=0-1,4-5", 0, 0, false}, {"items=0-1", 0, 0, false},
		{"bytes=0-9223372036854775807", 0, 0, false},
	} {
		off, n, ok := parseRange(c.in)
		if off != c.off || n != c.len || ok != c.ok {
			t.Errorf("%q: got %d %d %v", c.in, off, n, ok)
		}
	}
}

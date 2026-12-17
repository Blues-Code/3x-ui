package devicews

import (
	"strings"
	"testing"
)

func TestSplitDestination(t *testing.T) {
	type delta struct {
		domain   string
		up, down int64
		opened   bool
	}
	var got []delta
	m := sessionMeter{report: func(d string, u, v int64, o bool) { got = append(got, delta{d, u, v, o}) }}
	h := append(make([]byte, 17), 2, 0, 0, 1, 1, 187, 2, 12)
	h = append(h, "EXample.COM."...)
	m.record([]byte{0, 1}, false)
	for _, v := range h[:len(h)-1] {
		m.record([]byte{v}, true)
	}
	if len(got) != 0 {
		t.Fatal(got)
	}
	m.record([]byte(".data"), true)
	m.record([]byte("more"), true)
	m.record([]byte("reply"), false)
	m.flush()
	want := []delta{{"example.com", int64(len(h) + 4), 2, true}, {"example.com", 4, 0, false}, {"example.com", 0, 5, false}}
	if len(got) != len(want) {
		t.Fatal(got)
	}
	for i, v := range want {
		if got[i] != v {
			t.Fatal(got)
		}
	}
}

func TestUnknownDestination(t *testing.T) {
	for _, tail := range [][]byte{{0, 3}, {0, 1, 1, 187, 1}, {0, 2, 1, 187, 2, 3, 'a'}, {0, 1, 1, 187, 2, 255}} {
		calls := 0
		m := sessionMeter{report: func(d string, u, v int64, o bool) {
			calls++
			if d != "" || u != int64(17+len(tail)) || v != 0 || !o {
				t.Fatal(d, u, v, o)
			}
		}}
		m.record(append(make([]byte, 17), tail...), true)
		m.flush()
		if calls != 1 {
			t.Fatal(calls)
		}
	}
	for _, s := range []string{"127.0.0.1", "a..b", "-a.com", "a/b.com", strings.Repeat("a", 64) + ".com", strings.Repeat("abc.", 64)} {
		if normalizeDomain(s) != "" {
			t.Fatal(s)
		}
	}
}

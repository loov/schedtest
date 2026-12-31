package protocol

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"math"
	"strings"
	"testing"
)

func TestProgress(t *testing.T) {
	m := Model[int]{Next: func(s int, n *Steps[int]) {
		if s < 4 {
			n.Add("run", s+1, s != 3)
		}
		if s == 0 {
			n.Add("skip", 2, true)
		}
	}, Progress: []Response[int]{
		{"started", nil, func(s int) bool { return s == 1 || s == 2 }},
		{"returned", func(s int) bool { return s == 2 }, func(s int) bool { return s == 4 }},
	}}
	for step, next := range m.Successors(0) {
		if got, err := m.Replay([]Step{step}); err != nil || got != next {
			t.Fatal(step, next, got, err)
		}
	}
	r, err := m.Explore()
	if err == nil || r.Violation != "returned" {
		t.Fatal(r, err)
	}
	if s, e := m.Replay(r.Path); s != 3 || e != nil {
		t.Fatal(s, e)
	}
	m.Progress = m.Progress[:1]
	if r, err = m.Explore(); err != nil || r.States != 5 || r.Edges != 5 {
		t.Fatal(r, err)
	}
	m.Limit = 2
	if _, err = m.Explore(); err == nil {
		t.Fatal("accepted incomplete search")
	}
	m.Limit = 0
	m.Next = func(s int, n *Steps[int]) { n.Add("cycle", s, true) }
	if _, err = m.Explore(); err == nil {
		t.Fatal("accepted a cycle")
	}
}

func TestMergedSuffix(t *testing.T) {
	m := Model[int]{Next: func(s int, n *Steps[int]) {
		switch s {
		case 0:
			n.Add("short", 2, true)
			n.Add("trigger", 1, true)
		case 1:
			n.Add("merge", 2, true)
		case 2:
			n.Add("finish", 3, true)
		}
	}}
	for i := range 8 {
		m.Progress = append(m.Progress, Response[int]{fmt.Sprint("response", i), func(s int) bool { return s == 1 }, func(s int) bool { return i < 7 || s == 4 }})
	}
	for step, next := range m.Successors(0) {
		if got, err := m.Replay([]Step{step}); err != nil || got != next {
			t.Fatal(step, next, got, err)
		}
	}
	r, err := m.Explore()
	if err == nil || len(r.Path) != 3 || r.Path[0].Action != "trigger" {
		t.Fatal(r, err)
	}
	if _, err := m.Replay([]Step{{"stale", 0}}); err == nil {
		t.Fatal("stale replay accepted")
	}
	m.Terminal = func(s int) bool { return s == 4 }
	if r, _ := m.Explore(); r.Violation != "deadlock" {
		t.Fatal(r)
	}
}

func TestWitness(t *testing.T) {
	m := Model[int]{Next: func(s int, n *Steps[int]) {
		if s < 2 {
			n.Add("fail", 2, true)
		}
		if s == 0 {
			n.Add("wait", 1, true)
		}
	}, Progress: []Response[int]{{"finish", nil, func(s int) bool { return s == 3 }}}}
	path := []Step{{"wait", 1}, {"fail", 0}}
	for _, name := range []string{"finish", "error", "deadlock"} {
		switch name {
		case "error":
			m.Check = func(s int) string {
				if s == 2 {
					return "error"
				}
				return ""
			}
		case "deadlock":
			m.Check = nil
			m.Terminal = func(s int) bool { return false }
		}
		short := m.Shorten(path, name)
		got, err := m.Decode(Encode(short))
		if len(short) != 1 || err != nil || !m.Witness(got, name) || m.Witness(nil, name) || m.Witness(path, "unrelated") {
			t.Fatal(short, got, err)
		}
	}
	for _, code := range []string{"?", "_w", "AQEA", "Aw"} {
		if _, err := m.Decode(code); err == nil {
			t.Fatalf("accepted %q", code)
		}
	}
}

func TestShortenRenumbersOffers(t *testing.T) {
	m := Model[int]{Next: func(s int, n *Steps[int]) {
		if s == 0 {
			n.Add("wait", 1, true)
		}
		if s < 2 {
			n.Add("fail", 2, true)
		}
	}, Check: func(s int) string {
		if s == 2 {
			return "bad"
		}
		return ""
	}}
	path := []Step{{"wait", 0}, {"fail", 0}}
	got := m.Shorten(path, "bad")
	if len(got) != 1 || got[0].Index != 1 || !m.Witness(got, "bad") || m.Witness(path[1:], "bad") {
		t.Fatal(got)
	}
}

func TestEquivalent(t *testing.T) {
	var a, b Steps[int]
	a.Add("send", 1, true)
	b.Add("send", 3, false)
	parity := func(x, y int) bool { return x%2 == y%2 }
	if a.Equivalent(&b, parity) {
		t.Fatal("different stutter rule")
	}
	b.required = true
	if !a.Equivalent(&b, parity) {
		t.Fatal("equivalent successors")
	}
	b.edges[0].action = "receive"
	if a.Equivalent(&b, parity) {
		t.Fatal("different actions")
	}
}

func TestInvalidProgress(t *testing.T) {
	then := func(int) bool { return true }
	next := func(int, *Steps[int]) {}
	for _, names := range [][]string{{"done", "done"}, {"deadlock"}} {
		m := Model[int]{Next: next}
		for _, name := range names {
			m.Progress = append(m.Progress, Response[int]{name, nil, then})
		}
		if _, err := m.Explore(); err == nil {
			t.Errorf("accepted progress names %q", names)
		}
	}
}

func TestCoverAfterCheck(t *testing.T) {
	m := Model[int]{
		Next:  func(s int, n *Steps[int]) {},
		Check: func(int) string { return "bad" },
		Cover: []Goal[int]{{"initial", func(int) bool { return true }}},
	}
	r, err := m.Explore()
	if err == nil || r.Violation != "bad" || len(r.Covered) != 0 {
		t.Fatal(r, err)
	}
}

func TestMissingNext(t *testing.T) {
	var m Model[int]
	if _, err := m.Decode(Encode([]Step{{"x", 0}})); err == nil {
		t.Error("Decode accepted a model without Next")
	}
	if _, err := m.Replay([]Step{{"x", 0}}); err == nil {
		t.Error("Replay accepted a model without Next")
	}
	if m.Witness(nil, "x") {
		t.Error("Witness accepted a model without Next")
	}
	defer func() {
		if r := recover(); r == nil || !strings.HasPrefix(fmt.Sprint(r), "protocol:") {
			t.Error("Successors panic:", r)
		}
	}()
	for range m.Successors(0) {
	}
}

func TestDecodeOverflow(t *testing.T) {
	for _, tail := range [][]byte{{0x80}, bytes.Repeat([]byte{0xff}, 11)} {
		for _, n := range []int{0, 2} {
			calls := 0
			m := Model[int]{Next: func(s int, n *Steps[int]) { calls++; n.Add("x", s+1, true) }}
			code := base64.RawURLEncoding.EncodeToString(append(make([]byte, n), tail...))
			if _, err := m.Decode(code); err == nil || calls != n {
				t.Errorf("%q: %v, got %d calls, want %d", code, err, calls, n)
			}
		}
	}
}

// TestEncodeNegative reports a bad index where the caller made the
// mistake, not as a code that fails to decode later.
func TestEncodeNegative(t *testing.T) {
	defer func() {
		if r := recover(); r == nil || !strings.HasPrefix(fmt.Sprint(r), "protocol: ") {
			t.Fatal("Encode panic:", r)
		}
	}()
	t.Fatal(Encode([]Step{{"ok", 0}, {"bad", -1}}))
}

func TestExceptionalKeys(t *testing.T) {
	type state struct{ x any }
	m := Model[state]{Initial: state{1}, Check: func(s state) string {
		if x, ok := s.x.(float64); ok && math.Signbit(x) {
			return "negative"
		}
		return ""
	}, Next: func(s state, out *Steps[state]) {
		if s.x == 1 {
			out.Add("plus", state{0.0}, true)
			out.Add("minus", state{math.Copysign(0, -1)}, true)
		}
	}}
	if r, err := m.Explore(); err == nil || r.Violation != "negative" {
		t.Error(r, err)
	}
	m.Limit = 3
	m.Initial = state{math.NaN()}
	m.Next = func(s state, out *Steps[state]) { out.Add("loop", s, true) }
	if r, err := m.Explore(); err == nil || r.States != 0 {
		t.Error(r, err)
	}
	m.Initial = state{[]int{1}}
	if r, err := m.Explore(); err == nil || r.States != 0 {
		t.Error(r, err)
	}
}

func TestDecodeFreshOffers(t *testing.T) {
	m := Model[int]{Next: func(s int, n *Steps[int]) {
		if n.required {
			t.Fatal("stale required")
		}
		n.Add("next", s+1, true)
	}}
	if _, err := m.Decode(Encode([]Step{{"next", 0}, {"next", 0}})); err != nil {
		t.Fatal(err)
	}
}

func TestAmbiguousViolation(t *testing.T) {
	m := Model[int]{Next: func(s int, n *Steps[int]) {}, Check: func(int) string { return "done" }, Progress: []Response[int]{{"done", nil, func(int) bool { return false }}}}
	if r, err := m.Explore(); err == nil || r.Violation == "done" {
		t.Error(r, err)
	}
	if m.Witness(nil, "done") {
		t.Error("ambiguous response witness")
	}
}

func TestShortenRepeated(t *testing.T) {
	const n = 128
	calls := 0
	m := Model[int]{Next: func(s int, out *Steps[int]) {
		calls++
		out.Add("advance", s+1, true)
	}, Check: func(s int) string {
		if s == n {
			return "end"
		}
		return ""
	}}
	path := make([]Step, n)
	for i := range path {
		path[i].Action = "advance"
	}
	if got := m.Shorten(path, "end"); len(got) != n {
		t.Fatal(got)
	}
	// The original witness plus one candidate per power of two.
	if calls > 9*(n+1) {
		t.Fatalf("replayed identical paths, %d calls", calls)
	}
	if allocs := testing.AllocsPerRun(10, func() {
		if s, err := m.Replay(path); err != nil || s != n {
			t.Fatal(s, err)
		}
	}); allocs > 2 {
		t.Fatalf("replay allocated %g times", allocs)
	}
}

func TestShortenRepeatedAction(t *testing.T) {
	m := Model[int]{Next: func(s int, n *Steps[int]) {
		switch s {
		case 0:
			n.Add("wait", 1, true)
			n.Add("finish", 2, true)
			n.Add("finish", 3, true)
		case 1:
			n.Add("finish", 3, true)
		}
	}, Check: func(s int) string {
		if s == 3 {
			return "bad"
		}
		return ""
	}}
	path := []Step{{"wait", 0}, {"finish", 0}}
	got := m.Shorten(path, "bad")
	if len(got) != 1 || got[0].Index != 2 || !m.Witness(got, "bad") || !m.Witness(path, "bad") {
		t.Fatal(got)
	}
}

func TestShortenMovedOffer(t *testing.T) {
	// After removing wait, the original index can still have the
	// right name but take the witness to a different state.
	for _, target := range []int{1, 64, 65} {
		m := Model[int]{Next: func(s int, n *Steps[int]) {
			switch s {
			case 0:
				for i := range target + 1 {
					n.Add("finish", 2+i, true)
				}
				n.Add("wait", 1, true)
			case 1:
				n.Add("finish", 2+target, true)
			}
		}, Check: func(s int) string {
			if s == 2+target {
				return "bad"
			}
			return ""
		}}
		path := []Step{{"wait", target + 1}, {"finish", 0}}
		got := m.Shorten(path, "bad")
		if m.Witness(path[1:], "bad") || !m.Witness(path, "bad") || !m.Witness(got, "bad") {
			t.Fatalf("strict replay changed for %v, shortened to %v", path, got)
		}
		if (len(got) == 1) != (target <= 64) {
			t.Errorf("target %d: got %v", target, got)
		}
	}
}

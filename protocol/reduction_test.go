package protocol

import (
	"strings"
	"testing"
)

func TestCheckReduction(t *testing.T) {
	full := Model[int]{Next: func(s int, n *Steps[int]) {
		if s&1 == 0 {
			n.Add("a", s|1, true)
		}
		if s&2 == 0 {
			n.Add("b", s|2, true)
		}
	}}
	first := func(s int, n *Steps[int]) {
		if s&1 == 0 {
			n.Add("a", s|1, true)
		} else {
			full.Next(s, n)
		}
	}
	for i := range 4 {
		count, err := full.CheckReduction(i, first, nil)
		if err != nil || (count == 1) != (i == 0) {
			t.Fatal(i, count, err)
		}
	}
	for name, bad := range map[string]func(int, *Steps[int]){
		"removed all":     func(int, *Steps[int]) {},
		"extra":           func(s int, n *Steps[int]) { full.Next(s, n); n.Add("extra", 5, true) },
		"wrong order":     func(s int, n *Steps[int]) { n.Add("b", s|2, true) },
		"wrong state":     func(s int, n *Steps[int]) { n.Add("a", s|2, true) },
		"changed stutter": func(s int, n *Steps[int]) { n.Add("a", s|1, false) },
		"changed after b": func(s int, n *Steps[int]) {
			if s == 0 {
				first(s, n)
			}
		},
	} {
		if _, err := full.CheckReduction(0, bad, nil); err == nil {
			t.Errorf("accepted %s", name)
		}
	}
	if _, err := full.CheckReduction(0, first, func(a, b int) (int, bool) { return 0, false }); err == nil {
		t.Error("ignored conflict")
	}
	for _, disable := range []bool{false, true} {
		bad := Model[int]{Next: func(s int, n *Steps[int]) {
			if s == 1 {
				if !disable {
					n.Add("b", 7, true)
				}
				return
			}
			full.Next(s, n)
		}}
		if _, err := bad.CheckReduction(0, first, nil); err == nil {
			t.Error("accepted noncommuting steps")
		}
	}
}

func TestReductionWithVariants(t *testing.T) {
	m := Model[int]{Next: func(s int, n *Steps[int]) {
		if s&1 == 0 {
			n.Add("start", s|1, true)
		}
		if s&6 == 0 {
			n.Add("choose", s|2, false)
			n.Add("choose", s|4, false)
		}
	}}
	first := func(s int, n *Steps[int]) { n.Add("start", s|1, true) }
	if _, err := m.CheckReduction(0, first, nil); err == nil {
		t.Fatal("ambiguous variants")
	}
	count, err := m.CheckReduction(0, first, func(a, b int) (int, bool) { return a | b, true })
	if err != nil || count != 2 {
		t.Fatal(count, err)
	}
}

func TestReductionRepeatedAfterOmitted(t *testing.T) {
	// The omitted b enables a second a, so the successor after b is
	// ambiguous without a join function.
	m := Model[int]{Next: func(s int, n *Steps[int]) {
		if s&1 == 0 {
			n.Add("a", s|1, true)
			if s&2 != 0 {
				n.Add("a", s|1|4, true)
			}
		}
		if s&2 == 0 {
			n.Add("b", s|2, true)
		}
	}}
	first := func(s int, n *Steps[int]) {
		if s&1 == 0 {
			n.Add("a", s|1, true)
			if s&2 != 0 {
				n.Add("a", s|1|4, true)
			}
			return
		}
		m.Next(s, n)
	}
	_, err := m.CheckReduction(0, first, nil)
	if err == nil || !strings.Contains(err.Error(), "join") {
		t.Fatal(err)
	}
}

func TestOmittedDuplicate(t *testing.T) {
	m := Model[int]{Next: func(s int, n *Steps[int]) {
		if s&1 == 0 {
			n.Add("a", s|1, true)
		}
		if s&2 == 0 {
			n.Add("b", s|2, true)
		} else {
			n.Add("a", 7, true)
		}
	}}
	reduced := func(s int, n *Steps[int]) { n.Add("a", s|1, true) }
	if _, err := m.CheckReduction(0, reduced, nil); err == nil {
		t.Fatal("missing ambiguity")
	}
	if _, err := m.CheckReduction(0, reduced, func(a, b int) (int, bool) { return a | b, true }); err != nil {
		t.Fatal(err)
	}
}

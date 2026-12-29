package slices

import (
	st "github.com/loov/schedtest"
	"testing"
)

func checkCompiled(t *testing.T) {
	m := machineSSA()
	for _, opts := range []st.Options{{Verify: true}, {Compact: true, Audit: true}} {
		if got, err := m.Explore(opts); err != nil || !got.Complete {
			t.Fatal(got, err)
		}
	}
	s := m.Initial
	for _, label := range []string{"owner", "extend", "alias", "empty"} {
		s = m.Resume(s, st.Choice{Label: label})
		switch label {
		case "owner", "extend":
			if s.W4[0] != 9 || s.W5 == 0 {
				t.Fatal(s)
			}
		default:
			if s.W4 != [2]int{} || s.W5 != 0 {
				t.Fatal("unreachable scalar survived", s)
			}
		}
	}
	if s.W2 != 24 {
		t.Fatal(s)
	}
}

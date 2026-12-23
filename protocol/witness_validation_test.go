package protocol

import "testing"

func TestInvalidWitnessModel(t *testing.T) {
	p := Response[int]{Name: "wait", Then: func(int) bool { return false }}
	for _, tc := range []struct {
		name     string
		progress []Response[int]
	}{
		{"reserved", []Response[int]{{Name: "deadlock", Then: p.Then}}},
		{"duplicate", []Response[int]{p, p}},
		{"missing", []Response[int]{{Name: p.Name}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := Model[int]{Progress: tc.progress, Next: func(s int, n *Steps[int]) { n.Add("a", s+1, false) }}
			path := []Step{{"a", 0}}
			name := tc.progress[0].Name
			if m.Witness(path, name) {
				t.Error("accepted a witness for an invalid model")
			}
			if len(m.Shorten(path, name)) != 1 {
				t.Error("shortened invalid witness")
			}
		})
	}
}

func TestReservedViolations(t *testing.T) {
	for _, name := range []string{"deadlock", "state limit reached", "cycle in acyclic protocol", "inconsistent successors during replay", "state key must be comparable and contain no NaN"} {
		m := Model[int]{Next: func(int, *Steps[int]) {}, Check: func(int) string { return name }}
		if r, err := m.Explore(); err == nil || r.Violation != "" {
			t.Errorf("invariant %q: %+v %v", name, r, err)
		}
		m.Check = nil
		m.Progress = []Response[int]{{Name: name, Then: func(int) bool { return true }}}
		if _, err := m.Explore(); err == nil {
			t.Errorf("accepted response %q", name)
		}
	}
}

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

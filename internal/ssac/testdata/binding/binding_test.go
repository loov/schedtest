package binding_test

import (
	"os"
	"strings"
	"testing"

	st "github.com/loov/schedtest"
)

func TestBinding(t *testing.T) {
	src, err := os.ReadFile("setup_test.go")
	if err != nil {
		t.Fatal(err)
	}
	overlay := func(code string) st.ModelConfig {
		return st.ModelConfig{Overlay: map[string][]byte{"setup_test.go": []byte(code)}}
	}
	// Change the position, the literal at the same position, the set of
	// imports, and finally the operations in the actor.
	original := string(src)
	code := strings.Replace(original, "\n\nimport st", "\nimport \"time\"\nimport st", 1)
	cases := []struct {
		cfg st.ModelConfig
		n   int
	}{
		{overlay(original), 11},
		{overlay("\n" + original), 11},
		{overlay(strings.Replace(original, "!= 11", "!= 12", 1)), 12},
		{overlay(strings.Replace(code, "!= 11", "!= int(time.Second/time.Second)+12", 1)), 13},
		{overlay(strings.Replace(original, "n != 11", "map[int]int{n: 1}[14] != 1", 1)), 14},
	}
	var configs []st.ModelConfig
	for _, tc := range cases {
		configs = append(configs, tc.cfg)
	}
	st.RunTestWithVariants(t, configs, func(t *testing.T) {
		for _, tc := range append(cases, cases[0]) {
			m, err := st.CompileCaseWithConfig(tc.cfg, tc.n, table)
			if err != nil {
				t.Fatal(tc.n, err)
			}
			for range 2 {
				visited := 0
				opts := st.Options{Trace: func([]st.Choice) { visited++ }}
				if stats, err := m.Explore(opts); err != nil || !stats.Complete || visited == 0 {
					t.Fatal(tc.n, stats, err, visited)
				}
			}
		}
		missing := overlay(strings.Replace(original, "!= 11", "!= 15", 1))
		if _, err := st.CompileCaseWithConfig(missing, 15, table); err == nil || !strings.Contains(err.Error(), "undeclared source variant") {
			t.Fatal("unregistered edit", err)
		}
		m, err := st.Compile(func(s *st.Scenario) { s.Go("inline", func(a *st.Actor) { a.Step("yield") }) })
		if err != nil {
			t.Fatal(err)
		}
		if stats, err := m.Explore(st.Options{}); err != nil || !stats.Complete || stats.Steps != 2 {
			t.Fatal(stats, err)
		}
	})
}

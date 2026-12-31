package binding_test

import (
	"os"
	"strings"
	"testing"

	"github.com/loov/schedtest"
)

func TestBinding(t *testing.T) {
	src, err := os.ReadFile("setup_test.go")
	if err != nil {
		t.Fatal(err)
	}
	overlay := func(code string) schedtest.ModelConfig {
		return schedtest.ModelConfig{Overlay: map[string][]byte{"setup_test.go": []byte(code)}}
	}
	// Change the position, the literal at the same position, the set of
	// imports, and finally the operations in the actor.
	original := string(src)
	before, after, ok := strings.Cut(original, "\nimport ")
	if !ok {
		t.Fatal("setup_test.go has no import declaration")
	}
	code := before + "\nimport \"time\"\nimport " + after
	cases := []struct {
		cfg schedtest.ModelConfig
		n   int
	}{
		{overlay(original), 11},
		{overlay("\n" + original), 11},
		{overlay(strings.Replace(original, "!= 11", "!= 12", 1)), 12},
		{overlay(strings.Replace(code, "!= 11", "!= int(time.Second/time.Second)+12", 1)), 13},
		{overlay(strings.Replace(original, "n != 11", "map[int]int{n: 1}[14] != 1", 1)), 14},
	}
	var configs []schedtest.ModelConfig
	for _, tc := range cases {
		configs = append(configs, tc.cfg)
	}
	schedtest.RunWithVariants(t, configs, func(t *testing.T) {
		for _, tc := range append(cases, cases[0]) {
			m, err := tc.cfg.CompileCase(tc.n, table)
			if err != nil {
				t.Fatal(tc.n, err)
			}
			for range 2 {
				visited := 0
				opts := schedtest.Options{Trace: func([]schedtest.Choice) { visited++ }}
				if stats, err := m.Explore(opts); err != nil || !stats.Complete || visited == 0 {
					t.Fatal(tc.n, stats, err, visited)
				}
			}
		}
		missing := overlay(strings.Replace(original, "!= 11", "!= 15", 1))
		if _, err := missing.CompileCase(15, table); err == nil || !strings.Contains(err.Error(), "undeclared source variant") {
			t.Fatal("unregistered edit", err)
		}
		m, err := schedtest.Compile(func(s *schedtest.Scenario) { s.Go("inline", func(a *schedtest.Actor) { a.Step("yield") }) })
		if err != nil {
			t.Fatal(err)
		}
		if stats, err := m.Explore(schedtest.Options{}); err != nil || !stats.Complete || stats.Steps != 2 {
			t.Fatal(stats, err)
		}
	})
}

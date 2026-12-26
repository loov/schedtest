//go:build studybinding

package binding_test

import (
	"fmt"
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
	// A replacement that moves the declaration cannot reuse the
	// binary's setup position. Reject it before running any actor.
	moved := st.ModelConfig{Overlay: map[string][]byte{"setup_test.go": append([]byte("\n"), src...)}}
	if _, err := st.CompileCaseWithConfig(moved, 11, table); err == nil {
		t.Fatal("accepted a relocated setup")
	}
	// Reuse the same source position and vary a literal, then an import.
	for _, n := range []int{11, 12, 13, 11} {
		value := fmt.Sprint(n)
		code := string(src)
		if n == 13 {
			code = strings.Replace(code, "\n\nimport st", "\nimport \"time\"\nimport st", 1)
			value = "int(time.Second / time.Second) + 12"
		}
		code = strings.Replace(code, "!= 11", "!= "+value, 1)
		cfg := st.ModelConfig{Overlay: map[string][]byte{"setup_test.go": []byte(code)}}
		m, err := st.CompileCaseWithConfig(cfg, n, table)
		if err != nil {
			t.Fatal(err)
		}
		var visited int
		opts := st.Options{Trace: func([]st.Choice) { visited++ }}
		for range 2 {
			visited = 0
			if stats, err := m.Explore(opts); err != nil || !stats.Complete || visited == 0 {
				t.Fatal(n, stats, err, visited)
			}
		}
	}
	if os.Getenv("SCHEDTEST_STUDY_STALE") != "" {
		code := strings.Replace(string(src), "n != 11", "map[int]int{n: 1}[11] != 1", 1)
		cfg := st.ModelConfig{Overlay: map[string][]byte{"setup_test.go": []byte(code)}}
		_, err := st.CompileCaseWithConfig(cfg, 11, table)
		if err == nil || !strings.Contains(err.Error(), "setup_test.go:") || !strings.Contains(err.Error(), "missing compiled body") {
			t.Fatal("missing preflight diagnostic", err)
		}
	}
	m, err := st.Compile(func(s *st.Scenario) { s.Go("inline", func(a *st.Actor) { a.Step("yield") }) })
	if err != nil {
		t.Fatal(err)
	}
	if stats, err := m.Explore(st.Options{}); err != nil || !stats.Complete || stats.Steps != 2 {
		t.Fatal(stats, err)
	}
}

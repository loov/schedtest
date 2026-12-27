package boundary_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	st "github.com/loov/schedtest"
)

func twice(s string) string { return s + s }

func inActor(s *st.Scenario, text string) {
	s.Go("double", func(a *st.Actor) {
		prefix := fmt.Sprintf("%d", 3)
		a.Step("pause")
		text = twice(text)
		if text != prefix+prefix {
			panic("wrong text")
		}
	})
}

func inCheck(s *st.Scenario, text string) {
	s.Go("run", func(*st.Actor) {})
	s.Invariant(func() bool { return text+text != "" })
}

func inSetup(s *st.Scenario, text string) {
	x := text + text
	s.Go("run", func(*st.Actor) {
		if x == "" {
			panic("empty")
		}
	})
}

func TestCaseTextLimit(t *testing.T) {
	st.RunTest(t, func(t *testing.T) {
		// One byte beyond half the model's 64 MiB limit. No
		// scenario should allocate the doubled value.
		large := strings.Repeat("x", 1<<25+1)
		for _, setup := range []func(*st.Scenario, string){inSetup, inActor, inCheck} {
			m, err := st.CompileCase("3", setup)
			if err != nil {
				t.Fatal(err)
			}
			if got, err := m.Explore(st.Options{Compact: true, Audit: true}); err != nil || !got.Complete {
				t.Fatal(got, err)
			}
		}
		if _, err := st.CompileCase(large, inSetup); !errors.As(err, new(st.Limitation)) {
			t.Fatal("setup", err)
		}
		for _, setup := range []func(*st.Scenario, string){inActor, inCheck} {
			m, err := st.CompileCase(large, setup)
			if err != nil {
				t.Fatal(err)
			}
			for _, opts := range []st.Options{{}, {Compact: true, Audit: true}} {
				if got, err := m.Explore(opts); got.Complete || !errors.As(err, new(st.Limitation)) {
					t.Fatal(opts, got, err)
				}
			}
		}
	})
}

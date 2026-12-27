package boundary

import (
	"os"
	"testing"

	st "github.com/loov/schedtest"
)

func count(s *st.Scenario) {
	var n int
	s.Group("add", 2, func(a *st.Actor) {
		old := n
		a.Step("pause")
		n = old + 1
	})
	s.Invariant(func() bool { return n <= 2 })
}

func TestCounter(t *testing.T) {
	t.Parallel()
	st.RunTest(t, func(t *testing.T) {
		once(t)
		for range 2 {
			traces := 0
			stats := st.Check(t, count, st.Options{Trace: func([]st.Choice) { traces++ }})
			if !stats.Complete || traces == 0 {
				t.Fatal(stats, traces)
			}
		}
	})
}

func TestInline(t *testing.T) {
	t.Parallel()
	st.RunTest(t, func(t *testing.T) {
		once(t)
		stats := st.Check(t, func(s *st.Scenario) {
			s.Go("inline", func(a *st.Actor) { a.Step("pause") })
		}, st.Options{Compact: true, Audit: true})
		if stats.Steps != 2 || !stats.Complete {
			t.Fatal(stats)
		}
	})
}

func TestOrdinary(t *testing.T) { once(t) }

func once(t *testing.T) {
	t.Helper()
	if dir := os.Getenv("BOUNDARY_RECORD"); dir != "" {
		f, err := os.OpenFile(dir+"/"+t.Name(), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func unsupported(s *st.Scenario) {
	m := make(map[int]int)
	s.Go("map", func(*st.Actor) { m[1]++ })
}

func TestUnsupported(t *testing.T) {
	if os.Getenv("BOUNDARY_NEGATIVE") == "" {
		t.Skip()
	}
	st.RunTest(t, func(t *testing.T) { st.Check(t, unsupported, st.Options{}) })
}

func TestGroup(t *testing.T) {
	st.RunTest(t, func(t *testing.T) {
		for _, name := range []string{"left", "right", "skipped"} {
			t.Run(name, func(t *testing.T) {
				if os.Getenv("BOUNDARY_SELECT") != "" && (name != "left" || !testing.Short()) {
					t.Fatal("unexpected selection", t.Name())
				}
				st.Check(t, count, st.Options{})
			})
		}
	})
}

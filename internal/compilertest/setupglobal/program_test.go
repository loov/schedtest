package setupglobal

import (
	"testing"

	"github.com/loov/schedtest"
)

func TestShared(t *testing.T) {
	for name, setup := range map[string]func(*schedtest.Scenario){"Reset": Reset, "Relay": Relay, "Lanes": Lanes, "Declared": Declared, "Push": Push} {
		t.Run(name, func(t *testing.T) {
			m, err := (schedtest.ModelConfig{SharedMemory: true}).Compile(setup)
			if err != nil {
				t.Fatal(err)
			}
			for _, r := range []schedtest.Reduction{schedtest.ReductionNone, schedtest.ReductionEntry, schedtest.ReductionPartialOrder, schedtest.ReductionDynamicOrder, schedtest.ReductionDPOR} {
				got, err := m.Explore(schedtest.Options{Reduction: r, Verify: r != schedtest.ReductionNone})
				if err != nil || !got.Complete {
					t.Fatal(r, got, err)
				}
			}
		})
	}
}

func TestCaseIsolation(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		for _, n := range []int{0, 3, 2} {
			m, err := schedtest.CompileCase(n, Width)
			if err != nil {
				t.Fatal(err)
			}
			width := max(n, 1)
			// Each first choice i leaves width+i variants at the next choice.
			for range 2 {
				got, err := m.Explore(schedtest.Options{Exhaustive: true})
				if err != nil || !got.Complete || got.Runs != width*(3*width-1)/2 {
					t.Fatal(n, got, err)
				}
				if total != 47 {
					t.Fatal("host global changed", total)
				}
			}
		}
		m, err := schedtest.Compile(Relay)
		if err != nil {
			t.Fatal(err)
		}
		write, read := m.Access(m.Initial, 0), m.Access(m.Initial, 1)
		if write.Write&read.Read == 0 {
			t.Fatal("missing global dependency", write, read)
		}
	})
}

func TestCaseDeclared(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		for _, n := range []int{0, 3, 0} {
			m, err := schedtest.CompileCase(n, Conditional)
			if err != nil {
				t.Fatal(err)
			}
			want := n
			if n == 0 {
				want = 47
			}
			got, err := m.Explore(schedtest.Options{Exhaustive: true})
			if err != nil || !got.Complete || got.Runs != want {
				t.Fatal(n, got, err)
			}
		}

		m, err := schedtest.Compile(Declared)
		if err != nil {
			t.Fatal(err)
		}
		for range 2 {
			got, err := m.Explore(schedtest.Options{Compact: true, Audit: true})
			if err != nil || !got.Complete || got.States != 10 || got.Steps != 17 {
				t.Fatal(got, err)
			}
			if !ready || word != "ready" || count != 0 || total != 47 {
				t.Fatal("host globals changed", ready, word, count, total)
			}
		}
	})
}

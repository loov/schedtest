package progress

import (
	"errors"
	"testing"

	st "github.com/loov/schedtest"
)

func checkProgress(t *testing.T, m st.Machine[st.ModelState], opts st.Options, wantFailure bool) {
	t.Helper()
	_, err := m.Explore(opts)
	if !wantFailure {
		if err != nil {
			t.Fatal(opts, err)
		}
		return
	}
	p, ok := errors.AsType[st.ProgressError](err)
	if !ok || p.CycleStart != -1 {
		t.Fatal(opts, err)
	}
}

func TestProgress(t *testing.T) {
	st.RunTest(t, func(t *testing.T) {
		for target := 0; target <= 3; target++ {
			m, err := st.CompileCase(target, Change)
			if err != nil {
				t.Fatal(err)
			}
			if m.Eventually == nil || m.Eventually(m.Initial) != (target == 0) {
				t.Fatal(target)
			}
			checkProgress(t, m, st.Options{}, target == 3)
			checkProgress(t, m, st.Options{Stutter: true}, target != 0)
			m.Eventually = func(st.ModelState) bool { return false }
			checkProgress(t, m, st.Options{}, true)
		}
		m, err := st.Compile(Responses)
		if err != nil {
			t.Fatal(err)
		}
		if len(m.Responses) != 2 || m.Responses[1].Name != "finish" {
			t.Fatal(m.Responses)
		}
		checkProgress(t, m, st.Options{}, false)
		checkProgress(t, m, st.Options{Auto: true}, false)
		if _, err := m.Explore(st.Options{Reduction: st.ReductionPartialOrder, Verify: true}); err == nil {
			t.Fatal("progress search accepted a reduction")
		}
		end := &m.Responses[1]
		then := end.Then
		end.Then = func(st.ModelState) bool { return false }
		checkProgress(t, m, st.Options{}, true)
		end.When = func(st.ModelState) bool { return false }
		checkProgress(t, m, st.Options{}, false)
		end.Then = then
	})
}

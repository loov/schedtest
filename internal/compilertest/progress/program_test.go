package progress

import (
	"errors"
	"testing"

	"github.com/loov/schedtest"
)

func checkProgress(t *testing.T, m schedtest.Compiled, opts schedtest.Options, wantFailure bool) {
	t.Helper()
	_, err := m.Explore(opts)
	if !wantFailure {
		if err != nil {
			t.Fatal(opts, err)
		}
		return
	}
	p, ok := errors.AsType[schedtest.ProgressError](err)
	if !ok || p.CycleStart != -1 {
		t.Fatal(opts, err)
	}
}

func TestProgress(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		for target := 0; target <= 3; target++ {
			m, err := schedtest.CompileCase(target, Change)
			if err != nil {
				t.Fatal(err)
			}
			if m.Eventually == nil || m.Eventually(m.Initial) != (target == 0) {
				t.Fatal(target)
			}
			checkProgress(t, m, schedtest.Options{}, target == 3)
			checkProgress(t, m, schedtest.Options{Stutter: true}, target != 0)
			m.Eventually = func(schedtest.ModelState) bool { return false }
			checkProgress(t, m, schedtest.Options{}, true)
		}
		m, err := schedtest.Compile(Responses)
		if err != nil {
			t.Fatal(err)
		}
		if len(m.Responses) != 2 || m.Responses[1].Name != "finish" {
			t.Fatal(m.Responses)
		}
		checkProgress(t, m, schedtest.Options{}, false)
		checkProgress(t, m, schedtest.Options{Auto: true}, false)
		if _, err := m.Explore(schedtest.Options{Reduction: schedtest.ReductionPartialOrder, Verify: true}); err == nil {
			t.Fatal("progress search accepted a reduction")
		}
		end := &m.Responses[1]
		then := end.Then
		end.Then = func(schedtest.ModelState) bool { return false }
		checkProgress(t, m, schedtest.Options{}, true)
		end.When = func(schedtest.ModelState) bool { return false }
		checkProgress(t, m, schedtest.Options{}, false)
		end.Then = then
	})
}

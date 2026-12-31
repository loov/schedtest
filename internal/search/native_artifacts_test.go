package search_test

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/loov/schedtest/internal/search"
	"github.com/loov/schedtest/native"
)

// A bound changes which pending states form a cycle even on a fixed path.
func TestReplayBound(t *testing.T) {
	setup := func(s *native.Scenario) {
		s.State = func(*native.State) {}
		s.Eventually(func() bool { return false })
		s.Scheduler.Go(func(a *native.Actor) {
			for a.Step("tick") {
			}
		})
	}
	for _, bound := range []int{0, 2} {
		opts := search.Options{MaxSteps: 1, PreemptionBound: new(bound)}
		_, err := native.Explore(t, setup, opts)
		f, ok := errors.AsType[*search.Failure](err)
		if !ok || !search.Has[search.PathLimit](err) {
			t.Fatal(err)
		}
		retry := search.ReplayNativeOptions(opts)
		retry.Schedule = search.Schedule(f.Reproducer())
		if _, err := native.Explore(t, setup, retry); !search.Has[search.PathLimit](err) {
			t.Errorf("shortening changed the failure: %v", err)
		}
		*opts.PreemptionBound = 99
		search.Rerun(t, f, func(o search.Options) (search.Stats, error) { return native.Explore(t, setup, o) })
		src, err := f.ReplayOptions()
		if err != nil || src != fmt.Sprintf(`func()schedtest.Options{bound:=%d;return schedtest.Options{Schedule:"0",MaxSteps:1,PreemptionBound:&bound}}()`, bound) {
			t.Errorf("bound %d: %s, %v", bound, src, err)
		}
	}
}

func TestReplayAudit(t *testing.T) {
	setup := func(s *native.Scenario) {
		var f native.Fragment
		n := 0
		s.State = func(st *native.State) { f.Append(st, func(st *native.State) { st.Int(n) }) }
		s.Go("write", func(*native.Actor) { n++ })
	}
	opts := search.Options{Audit: true}
	_, err := native.Explore(t, setup, opts)
	f, ok := errors.AsType[*search.Failure](err)
	if !ok || !search.Has[*search.PanicFailure](err) {
		t.Fatal(err)
	}
	src, err := f.ReplayOptions()
	if err != nil || src != `schedtest.Options{Schedule:"0",MaxSteps:1000,Audit:0==0}` {
		t.Errorf("missing native audit: %s, %v", src, err)
	}
	var source bytes.Buffer
	if err := f.WriteRegression(&source, "demo", "TestFound", "newPlan"); err != nil {
		t.Fatal(err)
	}
	if st, err := native.Explore(t, setup, search.RegressionOptions(t, source.String())); !st.Replayed || !search.Has[*search.PanicFailure](err) {
		t.Errorf("regression lost the stale fragment: %v", err)
	}
	retry := search.ReplayNativeOptions(opts)
	retry.Schedule = search.Schedule(f.Reproducer())
	if _, err := native.Explore(t, setup, retry); !search.Has[*search.PanicFailure](err) {
		t.Errorf("shortening lost the stale fragment: %v", err)
	}
}

func TestHTMLUntrackedCauses(t *testing.T) {
	_, nativeErr := native.Explore(t, func(s *native.Scenario) {
		s.Go("actor", func(a *native.Actor) { a.Step("first"); a.Step("second"); a.Fatal("stop") })
	}, search.Options{})
	plan := search.ChainMachine()
	plan.Site = func(int, int) string { return "step" }
	_, generated := plan.Explore(search.Options{})
	for _, err := range []error{nativeErr, generated} {
		f, ok := errors.AsType[*search.Failure](err)
		if !ok || len(f.Events) < 2 {
			t.Fatal(err)
		}
		page, events := search.HTMLEvents(t, f)
		if events[1].Causes != nil || !strings.Contains(page, `id="chain" type="checkbox" disabled`) || !strings.Contains(page, "Dependencies were not recorded") {
			t.Errorf("claimed to know the dependencies of %v", events)
		}
	}
	// An explicitly empty set of dependencies is known.
	f := search.Failure{Events: []search.Event{{Step: 1, Causes: []int{}}, {Step: 2, Causes: []int{1}}}}
	page, events := search.HTMLEvents(t, &f)
	if events[0].Causes == nil || strings.Contains(page, `id="chain" type="checkbox" disabled`) || strings.Contains(page, "Dependencies were not recorded") {
		t.Error("lost the recorded dependency chain")
	}
}

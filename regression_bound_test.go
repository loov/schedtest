package schedtest_test

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/loov/schedtest"
)

func TestRegressionShadowedBuiltins(t *testing.T) {
	dir := docModule(t)
	const pkg = `package demo
import ("testing"; "github.com/loov/schedtest")
func new[T any](T) *T { return nil }
type plan struct{}
func int() plan { return plan{} }
func (plan) Replay(t *testing.T, opts schedtest.Options) {
	if opts.PreemptionBound == nil || *opts.PreemptionBound != 0 { t.Fatal("lost bound") }
}
`
	var src bytes.Buffer
	_, err := schedtest.Explore(t, func(s *schedtest.Scenario) {
		s.Go("actor", func(*schedtest.Actor) { panic("fail") })
	}, schedtest.Options{PreemptionBound: new(0)})
	f, ok := errors.AsType[*schedtest.Failure](err)
	if !ok {
		t.Fatal(err)
	}
	if err := f.WriteRegression(&src, "demo", "TestFound", "int"); err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string]string{"plan_test.go": pkg, "found_test.go": src.String()} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if out, err := goTest(dir, "."); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
}

// A stale Fragment fails only when the native runner calls State.
// Execute both generated tests so just preserving Audit in the options
// cannot mask a change of runner.
func TestNativeRegressionAudit(t *testing.T) {
	_, err := schedtest.Explore(t, func(s *schedtest.Scenario) {
		var f schedtest.Fragment
		n := 0
		s.State = func(st *schedtest.State) { f.Append(st, func(st *schedtest.State) { st.Int(n) }) }
		s.Go("write", func(*schedtest.Actor) { n++ })
	}, schedtest.Options{Audit: true})
	f, ok := errors.AsType[*schedtest.Failure](err)
	if !ok || !strings.Contains(err.Error(), "stale fragment") {
		t.Fatal(err)
	}
	dir := docModule(t)
	const pkg = `package demo
import "github.com/loov/schedtest"
func audit(r *schedtest.Run, n *int) {
	var f schedtest.Fragment
	r.State = func(st *schedtest.State) { f.Append(st, func(st *schedtest.State) { st.Int(*n) }) }
}
func setup(s *schedtest.Scenario) {
	n := 0
	audit(s.Run, &n)
	s.Go("write", func(*schedtest.Actor) { n++ })
}
func plan() schedtest.Plan[int] {
	return schedtest.Plan[int]{
		Machine: schedtest.Machine[int]{
			Actors: 1,
			Offer: func(n, id int) (string, int) { return "write", 1-n },
			Resume: func(n int, c schedtest.Choice) int { return n+1 },
		},
		Setup: func(r *schedtest.Run, n int, check func(int) error) {
			audit(r, &n)
			r.Go(func(a *schedtest.Actor) { if a.Step("write") { n++ } })
		},
	}
}
`
	var plan, setup bytes.Buffer
	if err := f.WriteRegression(&plan, "demo", "TestPlan", "plan"); err != nil {
		t.Fatal(err)
	}
	if err := f.WriteScenario(&setup, "demo", "TestSetup", "setup", schedtest.ModelConfig{}); err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string]string{"demo_test.go": pkg, "plan_test.go": plan.String(), "setup_test.go": setup.String()} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, test := range []string{"TestPlan", "TestSetup"} {
		if out, err := goTest(dir, "-run", "^"+test+"$", "."); err == nil || !strings.Contains(out, "stale fragment") {
			t.Errorf("%s lost native audit: %v\n%s", test, err, out)
		}
	}
}

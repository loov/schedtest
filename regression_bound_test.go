package schedtest_test

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/loov/schedtest"
	"github.com/loov/schedtest/linear"
	"github.com/loov/schedtest/native"
)

func TestRegressionShadowedBuiltins(t *testing.T) {
	dir := docModule(t)
	const pkg = `package demo
import ("testing"; "github.com/loov/schedtest/machine")
func new[T any](T) *T { return nil }
type plan struct{}
func int() plan { return plan{} }
func (plan) Replay(t *testing.T, opts machine.Options) {
	if opts.PreemptionBound == nil || *opts.PreemptionBound != 0 { t.Fatal("lost bound") }
}
`
	var src bytes.Buffer
	_, err := native.Explore(t, func(s *schedtest.Scenario) {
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
	_, err := native.Explore(t, func(s *schedtest.Scenario) {
		var f native.Fragment
		n := 0
		s.State = func(st *native.State) { f.Append(st, func(st *native.State) { st.Int(n) }) }
		s.Go("write", func(*schedtest.Actor) { n++ })
	}, schedtest.Options{Audit: true})
	f, ok := errors.AsType[*schedtest.Failure](err)
	if !ok || !strings.Contains(err.Error(), "stale fragment") {
		t.Fatal(err)
	}
	dir := docModule(t)
	const pkg = `package demo
import "github.com/loov/schedtest/native"
import "github.com/loov/schedtest/machine"
func audit(r *native.Scheduler, n *int) {
	var f native.Fragment
	r.State = func(st *native.State) { f.Append(st, func(st *native.State) { st.Int(*n) }) }
}
func setup(s *native.Scenario) {
	n := 0
	audit(s.Scheduler, &n)
	s.Go("write", func(*native.Actor) { n++ })
}
func plan() machine.Plan[int] {
	return machine.Plan[int]{
		Machine: machine.Machine[int]{
			Actors: 1,
			Offer: func(n, id int) (string, int) { return "write", 1-n },
			Resume: func(n int, c native.Choice) int { return n+1 },
		},
		Setup: func(r *native.Scheduler, n int, check func(int) error) {
			audit(r, &n)
			r.Go(func(a *native.Actor) { if a.Step("write") { n++ } })
		},
	}
}
`
	var plan, setup bytes.Buffer
	if err := f.WriteRegression(&plan, "demo", "TestPlan", "plan"); err != nil {
		t.Fatal(err)
	}
	if err := native.WriteScenario(&setup, "demo", "TestSetup", "setup", f); err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string]string{"demo_test.go": pkg, "plan_test.go": plan.String(), "setup_test.go": setup.String()} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, src := range []string{plan.String(), setup.String()} {
		if strings.Contains(src, `"github.com/loov/schedtest"`) {
			t.Fatalf("standalone replay imported the compiler:\n%s", src)
		}
	}
	for _, test := range []string{"TestPlan", "TestSetup"} {
		if out, err := goTest(dir, "-run", "^"+test+"$", "."); err == nil || !strings.Contains(out, "stale fragment") {
			t.Errorf("%s lost native audit: %v\n%s", test, err, out)
		}
	}
}

// Both regressions must declare the edit before entering the child.
// With the original helper the actor fails on its first turn.
func TestCompiledRegressions(t *testing.T) {
	dir := docModule(t)
	const setups = `package demo
import (
 "github.com/loov/schedtest"
 "github.com/loov/schedtest/linear"
)
func setup(s *schedtest.Scenario) {
 s.Go("actor",func(a *schedtest.Actor){if !fixed(){a.Fatal("old helper")}})
}
var spec = linear.Spec[int,int,int,int]{
 Model:schedtest.ModelConfig{Overlay:map[string][]byte{"helper.go":[]byte("package demo\nfunc fixed()bool{return true}\n")}},
 Initial:func(v int)int{return v},
 Step:func(n,v int)(int,int){return n,v},
 Setup:func(s *schedtest.Scenario,h *schedtest.History[int,int],p *linear.Plan[int,int]){
  s.Go("actor",func(a *schedtest.Actor){if !fixed(){a.Fatal("old helper")}; h.End(h.Begin(1),1)})
 },
}
`
	f := schedtest.Failure{Path: []schedtest.Choice{{Actor: 0}}}
	var scenario, history bytes.Buffer
	cfg := schedtest.ModelConfig{Overlay: map[string][]byte{"helper.go": []byte("package demo\nfunc fixed()bool{return true}\n")}}
	if err := cfg.WriteScenario(&scenario, "demo", "TestScenario", "setup", &f); err != nil {
		t.Fatal(err)
	}
	c := linear.Case[int, int]{Actors: linear.Repeat(1, 1, 1)}
	if err := c.WriteRegression(&history, "demo", "TestHistory", "spec", &f); err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string]string{
		"setup_test.go":    setups,
		"helper.go":        "package demo\nfunc fixed()bool{return false}\n",
		"scenario_test.go": scenario.String(),
		"history_test.go":  history.String(),
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if out, err := goTest(dir, "-v", "."); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
}

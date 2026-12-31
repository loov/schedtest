package progress

import (
	"strings"
	"testing"

	"github.com/loov/schedtest"
)

// A call can suspend at the same PC with a different option order and
// count. The choice label alone cannot identify the right table.
func dynamicOptions(s *schedtest.Scenario) {
	var picked string
	s.Go("worker", func(a *schedtest.Actor) {
		names := []string{"unused", "keep", "drop"}[1:]
		if a.ChooseNamed("order", []string{"short", "long"}) == 1 {
			names = []string{"drop", "keep", "drop"}
		}
		picked = names[a.ChooseNamed("action", names)]
	})
	s.Predicate("kept", func() bool { return picked == "keep" })
}

// The table is dead after the choice. Even though both arms reach
// the same PC and offer two variants, their names differ.
func snapshotOptions(s *schedtest.Scenario) {
	s.Go("worker", func(a *schedtest.Actor) {
		names := []string{"keep", "drop"}
		first := &names[0]
		if a.ChooseNamed("order", []string{"direct", "reverse"}) != 0 {
			*first, names[1] = "drop", "keep"
		}
		a.ChooseNamed("action", names)
	})
}

func pick[T ~int](a *schedtest.Actor, names []string, n T) int {
	a.Step("pause")
	return a.ChooseNamed("action", names) + int(n)
}

func helperOptions(s *schedtest.Scenario) {
	s.Go("worker", func(a *schedtest.Actor) {
		names := []string{"first", "next"}
		alias := names
		alias[0] = "last"
		if names[pick(a, names, 0)] == "last" {
			a.Step("selected")
		}
	})
}

func sharedOptions(s *schedtest.Scenario) {
	names := []string{"ignore", "first", "last"}
	s.Group("worker", 2, func(a *schedtest.Actor) {
		view := names[1:]
		for range 2 {
			a.ChooseNamed("action", view)
		}
	})
}

func maybeEmpty(s *schedtest.Scenario) {
	s.Go("worker", func(a *schedtest.Actor) {
		names := []string{"first", "next"}
		if a.Choose("empty", 2) != 0 {
			names = names[:0]
		}
		a.ChooseNamed("pick", names)
	})
}

func manyNames(s *schedtest.Scenario) {
	s.Go("worker", func(a *schedtest.Actor) { a.ChooseNamed("pick", make([]string, 257)) })
}

func TestDynamicChoices(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		checkDynamicChoices(t)
		schedtest.Check(t, dynamicOptions, schedtest.Options{Schedule: "0,0.1,0.1"})
	})
}

func TestModelDynamicChoices(t *testing.T) { checkDynamicChoices(t) }

func checkDynamicChoices(t *testing.T) {
	t.Helper()
	for _, mode := range []schedtest.ModelMode{schedtest.ModelOptimized, schedtest.ModelReference, schedtest.ModelCompare} {
		cfg := schedtest.ModelConfig{Mode: mode}
		checkArrayOptions(t, cfg)
		m, err := cfg.Compile(dynamicOptions)
		if err != nil {
			t.Fatal(mode, err)
		}
		for _, tc := range []struct {
			order, schedule string
			count           int
		}{
			{"short", "0,0,0", 2},
			{"long", "0,0.1,0.1", 3},
		} {
			var script schedtest.Script
			script.Choose("worker", "order", tc.order)
			script.Choose("worker", "action", "keep")
			script.Expect("kept")
			path, err := script.Resolve(m)
			if err != nil || schedtest.Schedule(path) != tc.schedule {
				t.Fatal(mode, tc, path, err)
			}
			saved := m
			for _, step := range path[:2] {
				saved.Initial = saved.Resume(saved.Initial, step)
			}
			if label, n := saved.Offer(saved.Initial, 0); label != "action" || n != tc.count {
				t.Fatal(mode, tc, label, n)
			}
			var again schedtest.Script
			again.Choose("worker", "action", "keep")
			again.Expect("kept")
			if p, err := again.Resolve(saved); err != nil || schedtest.Schedule(p) != schedtest.Schedule(path[2:]) {
				t.Fatal(mode, tc, p, err)
			}
			if _, err := m.Explore(schedtest.Options{Schedule: tc.schedule}); err != nil {
				t.Fatal(mode, tc, err)
			}
		}
		for _, tc := range []struct{ order, option, want string }{
			{"short", "unused", "unknown choice"},
			{"long", "drop", "ambiguous choice"},
		} {
			var script schedtest.Script
			script.Choose("worker", "order", tc.order)
			script.Choose("worker", "action", tc.option)
			if path, err := script.Resolve(m); len(path) != 2 || err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatal(mode, tc, path, err)
			}
		}
		snapshots, err := cfg.Compile(snapshotOptions)
		if err != nil {
			t.Fatal(mode, err)
		}
		for _, tc := range []struct{ order, want string }{
			{"direct", "0,0,0"},
			{"reverse", "0,0.1,0.1"},
			{"direct", "0,0,0"},
		} {
			var script schedtest.Script
			script.Choose("worker", "order", tc.order)
			script.Choose("worker", "action", "keep")
			if path, err := script.Resolve(snapshots); err != nil || schedtest.Schedule(path) != tc.want {
				t.Fatal(mode, tc, path, err)
			}
		}
		for _, tc := range []struct {
			setup                    func(*schedtest.Scenario)
			actor, label, name, want string
		}{
			{mutableNames, "a", "pick", "last", "0,0"},
			{computedNames, "a", "pick", "last", "0,0,0"},
			{partialNames, "a", "pick", "last", "0,0"},
			{helperOptions, "worker", "action", "last", "0,0,0"},
			{sharedOptions, "worker[1]", "action", "last", "1,1.1"},
		} {
			m, err := cfg.Compile(tc.setup)
			if err != nil {
				t.Fatal(mode, tc, err)
			}
			var script schedtest.Script
			script.Choose(tc.actor, tc.label, tc.name)
			if path, err := script.Resolve(m); err != nil || schedtest.Schedule(path) != tc.want {
				t.Fatal(mode, tc, path, err)
			}
		}
	}
}

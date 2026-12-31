package progress

import (
	"errors"
	"slices"
	"testing"

	"github.com/loov/schedtest"
)

func TestScript(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		m, err := schedtest.Compile(Publish)
		if err != nil {
			t.Fatal(err)
		}
		var script schedtest.Script
		script.Expect("initial")
		if path := script.Check(t, m); len(path) != 0 {
			t.Fatal(path)
		}
		script.Until("writer", "published")
		script.Expect("published")
		script.Run("writer")
		script.Expect("finished")
		if path := script.Check(t, m); schedtest.Schedule(path) != "0,0" {
			t.Fatal(path)
		}
		script.Expect("initial")
		if path, err := script.Resolve(m); len(path) != 2 || !errors.As(err, new(*schedtest.Failure)) {
			t.Fatal(path, err)
		}
		var through schedtest.Script
		through.Through("writer", "writer")
		if path, err := through.Resolve(m); err != nil || len(path) != 2 {
			t.Fatal(path, err)
		}
		checkWitnesses(t, m, true)
		m.Terminal = func(schedtest.ModelState) error { return nil }
		checkWitnesses(t, m, true)
	})
}

func TestModelWitnesses(t *testing.T) {
	for _, cfg := range []schedtest.ModelConfig{{}, {Mode: schedtest.ModelReference}, {Mode: schedtest.ModelCompare}, {SharedMemory: true}} {
		m, err := cfg.Compile(Publish)
		if err != nil {
			t.Fatal(err)
		}
		checkWitnesses(t, m, cfg.Mode == schedtest.ModelOptimized)
	}
}

func checkWitnesses(t *testing.T, m schedtest.Compiled, merged bool) {
	t.Helper()
	options := []schedtest.Options{{}, {Auto: true}}
	// Reference and comparison searches keep every prefix. Reductions
	// and Verify require a machine that merges states.
	if merged {
		for _, r := range []schedtest.Reduction{schedtest.ReductionEntry, schedtest.ReductionPartialOrder, schedtest.ReductionDynamicOrder, schedtest.ReductionDPOR} {
			options = append(options, schedtest.Options{Reduction: r, Verify: true})
		}
	}
	for _, opts := range options {
		var hits []schedtest.Witness
		opts.OnCover = func(w schedtest.Witness) { hits = append(hits, w) }
		if _, err := m.Explore(opts); err != nil || len(hits) != 2 || hits[0].Name != "initial" || len(hits[0].Path) != 0 || hits[1].Name != "finished" || len(hits[1].Reduced) < 2 {
			t.Fatal(opts, hits, err)
		}
		for _, w := range hits {
			reached := false
			_, err := m.Explore(schedtest.Options{Schedule: schedtest.Schedule(w.Reduced), OnCover: func(v schedtest.Witness) { reached = reached || v.Name == w.Name }})
			if err != nil || !reached {
				t.Fatal(w, err)
			}
		}
	}
}

func TestLabels(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		for n := 1; n <= 2; n++ {
			m, err := schedtest.CompileCase(n, Workers)
			if err != nil {
				t.Fatal(err)
			}
			if id, err := m.ActorID("worker[0]"); err != nil || id != 2 {
				t.Fatal(id, err)
			}
			if _, err := m.ActorID("worker[1]"); (err != nil) != (n == 1) {
				t.Fatal(n, err)
			}
			if _, err := m.ActorID("dup"); err == nil {
				t.Fatal("ambiguous actor")
			}
			var pick schedtest.Script
			pick.Choose("worker[0]", "pick", "missing")
			if path, err := pick.Resolve(m); err == nil || len(path) != 1 {
				t.Fatal(path, err)
			}
			m.Offer = nil
			if id, err := m.ActorID("worker[0]"); err != nil || id != 2 {
				t.Fatal(id, err)
			}
		}
	})
}

func TestChanges(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		m, err := schedtest.Compile(Details)
		if err != nil {
			t.Fatal(err)
		}
		s := m.Resume(m.Initial, schedtest.Choice{})
		if m.Changes == nil {
			t.Fatal("missing source changes")
		}
		changes := m.Changes(m.Initial, s)
		if !slices.Equal(changes, []schedtest.Change{{Field: "words[1]", Before: `""`, After: `"ok\n"`}, {Field: "ready", Before: "false", After: "true"}, {Field: "count", Before: "0", After: "9223372036854775808"}}) {
			t.Fatal(changes)
		}
		if diff := m.Changes(s, m.Resume(s, schedtest.Choice{})); len(diff) != 0 {
			t.Fatal(diff)
		}
	})
}

func TestRecordChanges(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		for _, shared := range []bool{false, true} {
			cfg := schedtest.ModelConfig{SharedMemory: shared}
			m, err := cfg.Compile(recordChanges)
			if err != nil {
				t.Fatal(err)
			}
			if m.Changes == nil {
				t.Fatalf("shared %t: missing source changes", shared)
			}
			s := m.Initial
			var got []schedtest.Change
			for steps := 0; steps < 20; steps++ {
				if _, n := m.Offer(s, 0); n == 0 {
					break
				}
				next := m.Resume(s, schedtest.Choice{})
				got = append(got, m.Changes(s, next)...)
				s = next
			}
			var values []schedtest.Change
			for _, c := range got {
				if c.Field != "box.mu" {
					values = append(values, c)
				}
			}
			want := []schedtest.Change{
				{Field: "box.rows[1].words[1]", Before: `""`, After: `"ok\n"`},
				{Field: "box.rows[1].count", Before: "0", After: "2"},
				{Field: "done", Before: "false", After: "true"},
			}
			if !slices.Equal(values, want) {
				t.Fatalf("shared %t: got %+v, want %+v", shared, got, want)
			}
		}
	})
}

type changeInput = struct{ Rows [2]changeRow }

func TestRecordInputChanges(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		m, err := schedtest.CompileCase(&changeInput{}, func(s *schedtest.Scenario, input *changeInput) {
			s.Go("writer", func(*schedtest.Actor) {
				input.Rows[0].count++
			})
		})
		if err != nil {
			t.Fatal(err)
		}
		if m.Changes == nil {
			t.Fatal("missing source changes")
		}
		s := m.Resume(m.Initial, schedtest.Choice{})
		want := []schedtest.Change{{Field: "input.Rows[0].count", Before: "0", After: "1"}}
		if got := m.Changes(m.Initial, s); !slices.Equal(got, want) {
			t.Fatalf("got %+v, want %+v", got, want)
		}
	})
}

package progress

import (
	"errors"
	"slices"
	"testing"

	st "github.com/loov/schedtest"
)

func TestScript(t *testing.T) {
	st.RunTest(t, func(t *testing.T) {
		m, err := st.Compile(Publish)
		if err != nil {
			t.Fatal(err)
		}
		var script st.Script
		script.Expect("initial")
		if path := script.Check(t, m); len(path) != 0 {
			t.Fatal(path)
		}
		script.Until("writer", "published")
		script.Expect("published")
		script.Run("writer")
		script.Expect("finished")
		if path := script.Check(t, m); st.Schedule(path) != "0,0" {
			t.Fatal(path)
		}
		script.Expect("initial")
		if path, err := script.Resolve(m); len(path) != 2 || !errors.As(err, new(*st.Failure)) {
			t.Fatal(path, err)
		}
		var through st.Script
		through.Through("writer", "writer")
		if path, err := through.Resolve(m); err != nil || len(path) != 2 {
			t.Fatal(path, err)
		}
		checkWitnesses(t, m, true)
		m.Terminal = func(st.ModelState) error { return nil }
		checkWitnesses(t, m, true)
	})
}

func TestModelWitnesses(t *testing.T) {
	for _, cfg := range []st.ModelConfig{{}, {Mode: st.ModelReference}, {Mode: st.ModelCompare}, {SharedMemory: true}} {
		m, err := cfg.Compile(Publish)
		if err != nil {
			t.Fatal(err)
		}
		checkWitnesses(t, m, cfg.Mode == st.ModelOptimized)
	}
}

func checkWitnesses(t *testing.T, m st.Machine[st.ModelState], merged bool) {
	t.Helper()
	options := []st.Options{{}, {Auto: true}}
	// Reference and comparison searches keep every prefix. Reductions
	// and Verify require a machine that merges states.
	if merged {
		for _, r := range []st.Reduction{st.ReductionEntry, st.ReductionPartialOrder, st.ReductionDynamicOrder, st.ReductionDPOR} {
			options = append(options, st.Options{Reduction: r, Verify: true})
		}
	}
	for _, opts := range options {
		var hits []st.Witness
		opts.OnCover = func(w st.Witness) { hits = append(hits, w) }
		if _, err := m.Explore(opts); err != nil || len(hits) != 2 || hits[0].Name != "initial" || len(hits[0].Path) != 0 || hits[1].Name != "finished" || len(hits[1].Reduced) < 2 {
			t.Fatal(opts, hits, err)
		}
		for _, w := range hits {
			reached := false
			_, err := m.Explore(st.Options{Schedule: st.Schedule(w.Reduced), OnCover: func(v st.Witness) { reached = reached || v.Name == w.Name }})
			if err != nil || !reached {
				t.Fatal(w, err)
			}
		}
	}
}

func TestLabels(t *testing.T) {
	st.RunTest(t, func(t *testing.T) {
		for n := 1; n <= 2; n++ {
			m, err := st.CompileCase(n, Workers)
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
			var pick st.Script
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
	st.RunTest(t, func(t *testing.T) {
		m, err := st.Compile(Details)
		if err != nil {
			t.Fatal(err)
		}
		s := m.Resume(m.Initial, st.Choice{})
		if m.Changes == nil {
			t.Fatal("missing source changes")
		}
		changes := m.Changes(m.Initial, s)
		if !slices.Equal(changes, []st.Change{{Field: "words[1]", Before: `""`, After: `"ok\n"`}, {Field: "ready", Before: "false", After: "true"}, {Field: "count", Before: "0", After: "9223372036854775808"}}) {
			t.Fatal(changes)
		}
		if diff := m.Changes(s, m.Resume(s, st.Choice{})); len(diff) != 0 {
			t.Fatal(diff)
		}
	})
}

func TestRecordChanges(t *testing.T) {
	st.RunTest(t, func(t *testing.T) {
		for _, shared := range []bool{false, true} {
			cfg := st.ModelConfig{SharedMemory: shared}
			m, err := cfg.Compile(recordChanges)
			if err != nil {
				t.Fatal(err)
			}
			if m.Changes == nil {
				t.Fatalf("shared %t: missing source changes", shared)
			}
			s := m.Initial
			var got []st.Change
			for steps := 0; steps < 20; steps++ {
				if _, n := m.Offer(s, 0); n == 0 {
					break
				}
				next := m.Resume(s, st.Choice{})
				got = append(got, m.Changes(s, next)...)
				s = next
			}
			var values []st.Change
			for _, c := range got {
				if c.Field != "box.mu" {
					values = append(values, c)
				}
			}
			want := []st.Change{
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
	st.RunTest(t, func(t *testing.T) {
		m, err := st.CompileCase(&changeInput{}, func(s *st.Scenario, input *changeInput) {
			s.Go("writer", func(*st.Actor) {
				input.Rows[0].count++
			})
		})
		if err != nil {
			t.Fatal(err)
		}
		if m.Changes == nil {
			t.Fatal("missing source changes")
		}
		s := m.Resume(m.Initial, st.Choice{})
		want := []st.Change{{Field: "input.Rows[0].count", Before: "0", After: "1"}}
		if got := m.Changes(m.Initial, s); !slices.Equal(got, want) {
			t.Fatalf("got %+v, want %+v", got, want)
		}
	})
}

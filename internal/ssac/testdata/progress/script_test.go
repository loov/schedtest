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
		checkWitnesses(t, m, false)
		m.Terminal = func(st.ModelState) error { return nil }
		checkWitnesses(t, m, false)
	})
}

func TestModelWitnesses(t *testing.T) {
	for _, cfg := range []st.ModelConfig{{}, {Interpret: true}, {SharedMemory: true}} {
		m, err := cfg.Compile(Publish)
		if err != nil {
			t.Fatal(err)
		}
		checkWitnesses(t, m, true)
	}
}

func checkWitnesses(t *testing.T, m st.Machine[st.ModelState], model bool) {
	t.Helper()
	for _, opts := range []st.Options{{}, {Auto: true}, {Reduction: st.ReductionEntry, Verify: true}, {Reduction: st.ReductionPartialOrder, Verify: true}, {Reduction: st.ReductionDynamicOrder, Verify: true}, {Reduction: st.ReductionDPOR, Verify: true}} {
		if !model && opts.Reduction == st.ReductionEntry {
			continue
		}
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

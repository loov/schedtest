package boundary

import (
	"errors"
	"testing"

	st "github.com/loov/schedtest"
)

func referenceChoice(s *st.Scenario) {
	s.Go("write", func(a *st.Actor) {
		a.Step("write")
		a.ChooseNamed("write", []string{"slow", "fast"})
		a.Step("after")
	})
}

func referenceWrite(s *st.Scenario, n *int) {
	s.Go("writer", func(a *st.Actor) { *n += a.Choose("delta", 2) })
	s.Invariant(func() bool { return *n <= 1 })
}

func TestModelReference(t *testing.T) { checkReferenceModes(t) }

func checkReferenceModes(t *testing.T) {
	for _, tc := range []struct {
		name string
		mode st.ModelMode
	}{{"reference", st.ModelReference}, {"compare", st.ModelCompare}} {
		t.Run(tc.name, func(t *testing.T) { checkReference(t, tc.mode) })
	}
}

func TestCompiledReference(t *testing.T) {
	st.RunTest(t, func(t *testing.T) {
		checkReferenceModes(t)
		// Switching modes at the same registration must keep the
		// optimized view's stable IDs.
		optimized, err := st.Compile(referenceChoice)
		if err != nil {
			t.Fatal(err)
		}
		if optimized.Resume(optimized.Initial, st.Choice{}) != optimized.Resume(optimized.Initial, st.Choice{}) {
			t.Fatal("reference mode leaked into the default view")
		}
		shared, err := (st.ModelConfig{Mode: st.ModelReference, SharedMemory: true}).Compile(referenceChoice)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := shared.Explore(st.Options{}); err != nil || !got.Complete || got.Runs != 2 {
			t.Fatal(got, err)
		}
		for _, shared := range []bool{false, true} {
			cfg := st.ModelConfig{Mode: st.ModelReference, MaxInstructions: 1, SharedMemory: shared}
			if _, err := cfg.Compile(referenceChoice); !errors.As(err, new(st.Limitation)) {
				t.Fatal(err)
			}
			if _, err := st.CompileCaseWithConfig(cfg, new(int), referenceWrite); !errors.As(err, new(st.Limitation)) {
				t.Fatal(err)
			}
			cfg.MaxInstructions = 100
			m, err := cfg.Compile(referenceChoice)
			if err != nil {
				t.Fatal(err)
			}
			if got, err := m.Explore(st.Options{}); err != nil || !got.Complete || got.Runs != 2 {
				t.Fatal(got, err)
			}
		}
		for _, cfg := range []st.ModelConfig{
			{Mode: 255}, {Mode: st.ModelCompare, Interpret: true},
			{Mode: st.ModelReference, MaxInstructions: -1},
		} {
			if _, err := cfg.Compile(referenceChoice); err == nil {
				t.Fatal("ignored configuration", cfg)
			}
			if _, err := st.CompileCaseWithConfig(cfg, new(int), referenceWrite); err == nil {
				t.Fatal("ignored case configuration", cfg)
			}
		}

		// History uses the original typed replay only for an intact machine.
		var referenceBytes int64
		for _, mode := range []st.ModelMode{st.ModelReference, st.ModelCompare} {
			m, err := (st.ModelConfig{Mode: mode}).Compile(pendingSend)
			if err != nil {
				t.Fatal(err)
			}
			if mode == st.ModelReference {
				referenceBytes = m.StorageBytes()
			} else if m.StorageBytes() <= referenceBytes {
				t.Fatal("missing comparison peer", m.StorageBytes(), referenceBytes)
			}
			for _, waits := range []int{1, 0} {
				if waits == 0 {
					resume := m.Resume
					m.Resume = func(s st.ModelState, c st.Choice) st.ModelState { return resume(s, c) }
				}
				_, err := m.Explore(st.Options{Schedule: "0,0,1,2,2"})
				if f, ok := errors.AsType[*st.Failure](err); !ok || len(f.WaitFor) != waits {
					t.Fatal("wrong wait history", waits, err)
				}
			}
		}
	})
}

func checkReference(t *testing.T, mode st.ModelMode) {
	cfg := st.ModelConfig{Mode: mode}
	m, err := cfg.Compile(referenceChoice)
	if err != nil {
		t.Fatal(err)
	}
	first := m.Resume(m.Initial, st.Choice{})
	size := m.StorageBytes()
	if second := m.Resume(m.Initial, st.Choice{}); first == second || m.StorageBytes() <= size {
		t.Fatal("merged duplicate prefix", first, second, size, m.StorageBytes())
	}
	var script st.Script
	script.Choose("write", "write", "fast")
	if path, err := script.Resolve(m); err != nil || st.Schedule(path) != "0,0,0.1" {
		t.Fatal(path, err)
	}
	// Both choices suspend at "after" in the same typed state. A
	// search through the generated value type would skip one suffix.
	if got := cfg.Check(t, referenceChoice, st.Options{}); !got.Complete || got.Runs != 2 || got.States != 6 || got.Steps != 6 {
		t.Fatal(got)
	}
	for _, opts := range []st.Options{{Verify: true}, {Reduction: st.ReductionEntry}, {Reduction: st.ReductionDPOR}} {
		if _, err := m.Explore(opts); err == nil {
			t.Fatal("accepted reduction on full copies", opts)
		}
	}

	// The choice runs first. Both alternatives read the captured
	// pointer and its target, then write the result.
	shared := cfg
	shared.SharedMemory = true
	w, err := st.CompileCaseWithConfig(shared, new(int), referenceWrite)
	if err != nil {
		t.Fatal(err)
	}
	if got := w.Search(t, st.Options{Exhaustive: true}); got.Runs != 2 || got.Steps != 9 {
		t.Fatal("shared reference steps", got)
	}

	input := 1
	writer, err := st.CompileCaseWithConfig(cfg, &input, referenceWrite)
	if err != nil {
		t.Fatal(err)
	}
	input = 0
	if writer.Resume(writer.Initial, st.Choice{}) == writer.Resume(writer.Initial, st.Choice{}) {
		t.Fatal("merged case prefixes")
	}
	_, failure := writer.Explore(st.Options{})
	if _, ok := errors.AsType[st.Violation](failure); !ok {
		t.Fatal(failure)
	}
	if got, err := writer.ReplayNative(t, failure); err != nil || !got.Reproduced || got.Schedule != "0,0.1" || input != 0 {
		t.Fatal(got, err, input)
	}
}

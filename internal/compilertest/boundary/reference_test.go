package boundary

import (
	"errors"
	"testing"

	"github.com/loov/schedtest"
)

func referenceChoice(s *schedtest.Scenario) {
	s.Go("write", func(a *schedtest.Actor) {
		a.Step("write")
		a.ChooseNamed("write", []string{"slow", "fast"})
		a.Step("after")
	})
}

func referenceWrite(s *schedtest.Scenario, n *int) {
	s.Go("writer", func(a *schedtest.Actor) { *n += a.Choose("delta", 2) })
	s.Invariant(func() bool { return *n <= 1 })
}

func checkReferenceModes(t *testing.T) {
	for _, tc := range []struct {
		name string
		mode schedtest.ModelMode
	}{{"reference", schedtest.ModelReference}, {"compare", schedtest.ModelCompare}} {
		t.Run(tc.name, func(t *testing.T) { checkReference(t, tc.mode) })
	}
}

func TestCompiledReference(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		checkReferenceModes(t)
		// Switching modes at the same registration must keep the
		// optimized view's stable IDs.
		optimized, err := schedtest.Compile(referenceChoice)
		if err != nil {
			t.Fatal(err)
		}
		if optimized.Resume(optimized.Initial, schedtest.Choice{}) != optimized.Resume(optimized.Initial, schedtest.Choice{}) {
			t.Fatal("reference mode leaked into the default view")
		}
		shared, err := (schedtest.ModelConfig{Mode: schedtest.ModelReference, SharedMemory: true}).Compile(referenceChoice)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := shared.Explore(schedtest.Options{}); err != nil || !got.Complete || got.Runs != 2 {
			t.Fatal(got, err)
		}
		for _, shared := range []bool{false, true} {
			cfg := schedtest.ModelConfig{Mode: schedtest.ModelReference, MaxInstructions: 1, SharedMemory: shared}
			if _, err := cfg.Compile(referenceChoice); !errors.As(err, new(schedtest.Limitation)) {
				t.Fatal(err)
			}
			if _, err := cfg.CompileCase(new(int), referenceWrite); !errors.As(err, new(schedtest.Limitation)) {
				t.Fatal(err)
			}
			cfg.MaxInstructions = 100
			m, err := cfg.Compile(referenceChoice)
			if err != nil {
				t.Fatal(err)
			}
			if got, err := m.Explore(schedtest.Options{}); err != nil || !got.Complete || got.Runs != 2 {
				t.Fatal(got, err)
			}
		}
		for _, cfg := range []schedtest.ModelConfig{
			{Mode: 255},
			{Mode: schedtest.ModelReference, MaxInstructions: -1},
		} {
			if _, err := cfg.Compile(referenceChoice); err == nil {
				t.Fatal("ignored configuration", cfg)
			}
			if _, err := cfg.CompileCase(new(int), referenceWrite); err == nil {
				t.Fatal("ignored case configuration", cfg)
			}
		}

		// History uses the original typed replay only for an intact machine.
		var referenceBytes int64
		for _, mode := range []schedtest.ModelMode{schedtest.ModelReference, schedtest.ModelCompare} {
			m, err := (schedtest.ModelConfig{Mode: mode}).Compile(pendingSend)
			if err != nil {
				t.Fatal(err)
			}
			if mode == schedtest.ModelReference {
				referenceBytes = m.StorageBytes()
			} else if m.StorageBytes() <= referenceBytes {
				t.Fatal("missing comparison peer", m.StorageBytes(), referenceBytes)
			}
			for _, waits := range []int{1, 0} {
				if waits == 0 {
					resume := m.Resume
					m.Resume = func(s schedtest.ModelState, c schedtest.Choice) schedtest.ModelState { return resume(s, c) }
				}
				_, err := m.Explore(schedtest.Options{Schedule: "0,0,1,2,2"})
				if f, ok := errors.AsType[*schedtest.Failure](err); !ok || len(f.WaitFor) != waits {
					t.Fatal("wrong wait history", waits, err)
				}
			}
		}
	})
}

func checkReference(t *testing.T, mode schedtest.ModelMode) {
	cfg := schedtest.ModelConfig{Mode: mode}
	m, err := cfg.Compile(referenceChoice)
	if err != nil {
		t.Fatal(err)
	}
	first := m.Resume(m.Initial, schedtest.Choice{})
	size := m.StorageBytes()
	if second := m.Resume(m.Initial, schedtest.Choice{}); first == second || m.StorageBytes() <= size {
		t.Fatal("merged duplicate prefix", first, second, size, m.StorageBytes())
	}
	var script schedtest.Script
	script.Choose("write", "write", "fast")
	if path, err := script.Resolve(m); err != nil || schedtest.Schedule(path) != "0,0,0.1" {
		t.Fatal(path, err)
	}
	// Both choices suspend at "after" in the same typed state. A
	// search through the generated value type would skip one suffix.
	if got := cfg.Check(t, referenceChoice, schedtest.Options{}); !got.Complete || got.Runs != 2 || got.States != 6 || got.Steps != 6 {
		t.Fatal(got)
	}
	for _, opts := range []schedtest.Options{{Verify: true}, {Reduction: schedtest.ReductionEntry}, {Reduction: schedtest.ReductionDPOR}} {
		if _, err := m.Explore(opts); err == nil {
			t.Fatal("accepted reduction on full copies", opts)
		}
	}

	// The choice runs first. Both alternatives read the captured
	// pointer and its target, then write the result.
	shared := cfg
	shared.SharedMemory = true
	w, err := shared.CompileCase(new(int), referenceWrite)
	if err != nil {
		t.Fatal(err)
	}
	if got := w.Search(t, schedtest.Options{Exhaustive: true}); got.Runs != 2 || got.Steps != 9 {
		t.Fatal("shared reference steps", got)
	}

	input := 1
	writer, err := cfg.CompileCase(&input, referenceWrite)
	if err != nil {
		t.Fatal(err)
	}
	input = 0
	if writer.Resume(writer.Initial, schedtest.Choice{}) == writer.Resume(writer.Initial, schedtest.Choice{}) {
		t.Fatal("merged case prefixes")
	}
	_, failure := writer.Explore(schedtest.Options{})
	if _, ok := errors.AsType[schedtest.Violation](failure); !ok {
		t.Fatal(failure)
	}
	if got, err := writer.ReplayNative(t, failure); err != nil || !got.Reproduced || got.Schedule != "0,0.1" || input != 0 {
		t.Fatal(got, err, input)
	}
}

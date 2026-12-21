package schedtest

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"testing"
)

// brokenMethod is an error with one method that panics.
type brokenMethod struct{ name string }

func (b brokenMethod) call(name string) {
	if b.name == name {
		panic("broken " + name)
	}
}

func (b brokenMethod) Error() string  { b.call("Error"); return "broken" }
func (b brokenMethod) Unwrap() error  { b.call("Unwrap"); return io.EOF }
func (b brokenMethod) Is(error) bool  { b.call("Is"); return false }
func (b brokenMethod) As(any) bool    { b.call("As"); return false }
func (b brokenMethod) wrapped() error { return fmt.Errorf("wrapped: %w", b) }

// unprintable panics with itself, which fmt cannot recover from.
type unprintable struct{}

func (u unprintable) Error() string { panic(u) }

// TestBrokenErrors checks that a failure caused by an error whose methods
// panic is reported like any other. The search used to call those methods
// outside a recover and end the test binary.
func TestBrokenErrors(t *testing.T) {
	var none *fs.PathError
	for name, bad := range map[string]error{
		"typed nil": none, "wrapped nil": fmt.Errorf("read: %w", none), "joined nil": errors.Join(io.EOF, none),
		"Error": brokenMethod{"Error"}, "Unwrap": brokenMethod{"Unwrap"},
		"Is": brokenMethod{"Is"}, "As": brokenMethod{"As"},
		"wrapped As": brokenMethod{"As"}.wrapped(), "unprintable": unprintable{},
	} {
		returns := func([2]int) error { return bad }
		panics := func([2]int) error { panic(bad) }
		explore := func(setup func(*Run)) func(Options) (Stats, error) {
			return func(o Options) (Stats, error) { return runScenario(t, setup, o) }
		}
		machine := func(edit func(*Machine[[2]int])) func(Options) (Stats, error) {
			m := twoWriters()
			// A site makes Explore minimize and replay the failure.
			m.Site = func([2]int, int) string { return "site" }
			edit(&m)
			return m.Explore
		}
		for _, tt := range []struct {
			name    string
			panics  bool
			explore func(Options) (Stats, error)
			o       Options
		}{
			{"actor panic", true, explore(func(r *Run) { r.Go(func(a *Actor) { a.Step("x"); panic(bad) }) }), Options{}},
			{"native check", false, explore(func(r *Run) {
				r.Go(func(a *Actor) { a.Step("x") })
				r.Check = func() error { return bad }
			}), Options{}},
			{"blocked", false, explore(func(r *Run) {
				r.Go(func(a *Actor) { a.Await("x", func() int { return 0 }) })
				r.Blocked = func() error { return bad }
			}), Options{}},
			{"stop panic", true, explore(func(r *Run) { r.Stop = func() { panic(bad) } }), Options{}},
			{"resume panic", true, machine(func(m *Machine[[2]int]) {
				m.Resume = func([2]int, Choice) [2]int { panic(bad) }
			}), Options{}},
			{"check panic", true, machine(func(m *Machine[[2]int]) { m.Check = panics }), Options{}},
			{"check", false, machine(func(m *Machine[[2]int]) { m.Check = returns }), Options{}},
			{"terminal", false, machine(func(m *Machine[[2]int]) { m.Terminal = returns }), Options{}},
			{"checkpoint", false, machine(func(m *Machine[[2]int]) { m.Check = returns }), Options{Checkpoint: &Checkpoint{ID: "x"}}},
			{"workers", false, machine(func(m *Machine[[2]int]) { m.Check = returns }), Options{Workers: 2}},
			{"storage", false, machine(func(m *Machine[[2]int]) {
				m.Check = returns
				m.StorageBytes = func() int64 { return 0 }
			}), Options{MaxBytes: 1}},
			{"verify", false, machine(func(m *Machine[[2]int]) { m.Check = returns }), Options{Verify: true}},
			{"verify panic", true, machine(func(m *Machine[[2]int]) { m.Check = panics }), Options{Verify: true}},
		} {
			t.Run(name+"/"+tt.name, func(t *testing.T) {
				_, err := tt.explore(tt.o)
				f, ok := errors.AsType[*Failure](err)
				if !ok || f.Error() == "" {
					t.Fatal("expected a failure, got", err)
				}
				if errors.Is(err, fs.ErrClosed) || !errors.Is(err, bad) {
					t.Errorf("wrong errors.Is result for %v", f.Cause)
				}
				if f.Matches(err) != tt.panics {
					t.Errorf("matches %v, want %v", !tt.panics, tt.panics)
				}
				failureSignature(f.Cause)
				oldSignature(f.Cause)
				tt.o.Schedule, tt.o.Checkpoint = Schedule(f.Reproducer()), nil
				if _, again := tt.explore(tt.o); f.Matches(again) != tt.panics {
					t.Errorf("replay: %v", again)
				}
			})
		}
		if f := (&Failure{Cause: Violation("x")}); f.Matches(bad) {
			t.Errorf("%s: matches a violation", name)
		}
	}
}

// TestBrokenReplay checks the places that inspect an error other than the
// one the search found.
func TestBrokenReplay(t *testing.T) {
	var bad *fs.PathError
	// Deleting steps from the failing path reaches the broken error.
	m := twoWriters()
	m.Site = func([2]int, int) string { return "site" }
	m.Check = func(s [2]int) error {
		switch s {
		case [2]int{2, 2}:
			return Violation("both")
		case [2]int{0, 1}:
			return bad
		}
		return nil
	}
	if _, err := m.Explore(Options{}); !errors.Is(err, Violation("both")) {
		t.Error(err)
	}
	// Actor 1 stops actor 0, so the last step alone ends at Terminal.
	m = Machine[[2]int]{Actors: 2, Site: m.Site,
		Offer: func(s [2]int, i int) (string, int) {
			if s[1] == 0 && s[i] == 0 {
				return "step", 1
			}
			return "", 0
		},
		Resume: func(s [2]int, c Choice) [2]int { s[c.Actor] = 1; return s },
		Terminal: func(s [2]int) error {
			if s[0] == 0 {
				return bad
			}
			return Violation("both")
		},
	}
	if _, err := m.Explore(Options{}); !errors.Is(err, Violation("both")) {
		t.Error(err)
	}
	model, err := Compile(func(s *Scenario) { s.Go("a", func(a *Actor) { a.Step("x") }) })
	if err != nil {
		t.Fatal(err)
	}
	model.Check = func(ModelState) error { return bad }
	var script Script
	script.Run("a")
	if _, err := script.Resolve(model); !errors.Is(err, bad) {
		t.Error(err)
	}
	if _, err := MinimizeInputs(1, func(int) []int { return nil }, func(int) error { return bad }); err == nil {
		t.Error("lost the error")
	}
	mutation := SourceMutation{"source_mutation_test.go", "want !=" + " 41", "want != 42"}
	if _, err := mutation.Run(func(ModelConfig) (Stats, error) { return Stats{}, bad }); err == nil {
		t.Error("lost the error")
	}
}

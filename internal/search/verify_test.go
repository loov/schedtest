package search

import (
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// TestVerifyReductions catches a missing dependency between actors that
// overwrite the same value.
func TestVerifyReductions(t *testing.T) {
	// state records which actors finished and which wrote last.
	type state struct{ Done, Last int }
	m := Machine[state]{
		Actors: 2,
		Offer: func(s state, i int) (string, int) {
			if s.Done&(1<<i) == 0 {
				return "write", 1
			}
			return "", 0
		},
		Resume: func(s state, c Choice) state { return state{s.Done | 1<<c.Actor, c.Actor} },
		Access: func(s state, i int) Access { return Access{} },
	}
	if st, err := m.Explore(Options{Verify: true}); st.Complete || err == nil || !strings.Contains(err.Error(), "partial order") {
		t.Fatal(err)
	}
	m.Access = func(s state, i int) Access { return Access{Write: 1} }
	if st, err := m.Explore(Options{Verify: true}); err != nil || !st.Complete {
		t.Fatal(st, err)
	}
	m.Check = func(s state) error {
		if s.Done == 3 && s.Last == 0 {
			return Violation("lost order")
		}
		return nil
	}
	m.Access = func(s state, i int) Access { return Access{} }
	if _, err := m.Explore(Options{Verify: true}); err == nil || !strings.Contains(err.Error(), "lost order") {
		t.Fatal(err)
	}
}

// TestVerifyDistinctFailure checks that verification reports a different
// failure found by the reference search.
func TestVerifyDistinctFailure(t *testing.T) {
	m := tableMachine()
	m.Check = func(s tableState) error { return Violation("check") }
	m.Mutation.Apply = func(*tableState, Choice) { panic("other") }
	if _, err := m.Explore(Options{Verify: true}); err == nil || !strings.Contains(err.Error(), "other") {
		t.Fatal(err)
	}
}

// TestDynamicOrder checks that pruning independent steps preserves reachable
// states as dependencies change.
func TestDynamicOrder(t *testing.T) {
	m := twoWriters()
	full := m.Search(t, Options{})
	reduced := m.Search(t, Options{Reduction: ReductionDynamicOrder, Verify: true})
	if reduced.Steps >= full.Steps || reduced.States != full.States {
		t.Fatal(full, reduced)
	}
	// A dependency appears only on the second operation.
	m.Resume = func(s [2]int, c Choice) [2]int {
		if c.Actor == 1 && s[1] == 1 && s[0] == 1 {
			s[0] = 2
		}
		s[c.Actor]++
		return s
	}
	m.Search(t, Options{Reduction: ReductionDynamicOrder, Verify: true})
}

// FuzzReductions generates small value machines directly so each actor can
// change which cell it reads on its second step.
func FuzzReductions(f *testing.F) {
	f.Add(uint32(0))
	f.Add(uint32(0x134257))
	f.Add(uint32(0xffffff))
	f.Fuzz(func(t *testing.T, code uint32) {
		// state holds three actors' instruction positions and four shared cells.
		type state struct {
			PC   [3]uint8
			Data [4]uint8
		}
		operands := func(s state, i int) (uint32, uint32) {
			op := code >> (4 * (2*i + int(s.PC[i])))
			return op & 3, op >> 2 & 3
		}
		m := Machine[state]{
			Actors: 3,
			Offer: func(s state, i int) (string, int) {
				if s.PC[i] < 2 {
					return "update", 1
				}
				return "", 0
			},
			Resume: func(s state, c Choice) state {
				i := c.Actor
				r, w := operands(s, i)
				s.Data[w] = s.Data[r] + uint8(i+1)
				s.PC[i]++
				return s
			},
			Access: func(s state, i int) Access {
				if s.PC[i] == 2 {
					return Access{}
				}
				r, w := operands(s, i)
				return Access{Read: 1 << r, Write: 1 << w}
			},
		}
		if _, err := m.Explore(Options{Verify: true}); err != nil {
			t.Fatal(err)
		}
		if _, err := m.Explore(Options{Verify: true, Reduction: ReductionDPOR}); err != nil {
			t.Fatal(err)
		}
		for _, opts := range []Options{{}, {Reduction: ReductionPartialOrder}, {Reduction: ReductionDynamicOrder}, {Reduction: ReductionDPOR}} {
			run := func() []string {
				var paths []string
				opts.Trace = func(p []Choice) { paths = append(paths, Schedule(p)) }
				if st, err := m.Explore(opts); err != nil || !st.Complete {
					t.Fatal(st, err)
				}
				return paths
			}
			if !slices.Equal(run(), run()) {
				t.Fatal("nondeterministic traversal")
			}
		}
	})
}

// TestBacktracking checks that independent steps need only one order and
// conflicts create backtracking points.
func TestBacktracking(t *testing.T) {
	m := twoWriters()
	m.Access = func(s [2]int, i int) Access { return Access{Write: 1 << i} }
	if st := m.Search(t, Options{Verify: true, Reduction: ReductionDPOR}); st.Steps != 4 || st.Runs != 1 {
		t.Fatal(st)
	}
	// Actor 1's second operation is the first one to conflict.
	m.Resume = func(s [2]int, c Choice) [2]int {
		if c.Actor == 1 && s[1] == 1 && s[0] == 0 {
			s[0] = 3
		}
		s[c.Actor]++
		return s
	}
	m.Access = func(s [2]int, i int) Access {
		if i == 1 && s[1] == 1 {
			return Access{Write: 3}
		}
		return Access{Write: 1 << i}
	}
	if st := m.Search(t, Options{Verify: true, Reduction: ReductionDPOR}); st.Runs < 2 {
		t.Fatal(st)
	}
}

// TestInterchangeable checks that symmetry saves steps for identical actors
// and rejects an invalid grouping.
func TestInterchangeable(t *testing.T) {
	m := twoWriters()
	m.Unstarted = func(s [2]int, i int) bool { return s[i] == 0 }
	m = m.Interchangeable(0, 2)
	full := m.Search(t, Options{})
	reduced := m.Search(t, Options{Symmetry: true, Verify: true})
	if reduced.Steps >= full.Steps {
		t.Fatal(full, reduced)
	}
	m.Offer = func(s [2]int, i int) (string, int) {
		if s[i] <= i {
			return "write", 1
		}
		return "", 0
	}
	if _, err := m.Explore(Options{Symmetry: true, Verify: true}); err == nil {
		t.Fatal("missed asymmetric actors")
	}
}

// TestVerifyTwoBugs checks that a reduction is not blamed for reaching
// another bug first than the exhaustive search does, whatever error a
// check returns, and that a bug only the reduction has is still reported.
func TestVerifyTwoBugs(t *testing.T) {
	for _, bug := range []func(string) error{
		func(s string) error { return Violation(s) },
		errors.New,
		// Both bugs look alike.
		func(string) error { return Violation("bug") },
	} {
		first, second := bug("first bug"), bug("second bug")
		m := Machine[[3]bool]{Actors: 3,
			Offer: func(s [3]bool, i int) (string, int) {
				if s[i] {
					return "", 0
				}
				return "write", 1
			},
			Resume: func(s [3]bool, c Choice) [3]bool { s[c.Actor] = true; return s },
			// Actors 0 and 2 conflict. After actor 0 runs, the other two are
			// independent, so DPOR tries one order and skips the first bug.
			Access: func(s [3]bool, i int) Access { return Access{Write: 1 << (i % 2)} },
			Check: func(s [3]bool) error {
				switch s {
				case [3]bool{true, false, true}:
					return first
				case [3]bool{false, true, false}:
					return second
				}
				return nil
			},
		}
		_, err := m.Explore(Options{Verify: true, Reduction: ReductionDPOR})
		if f, ok := err.(*Failure); !ok || f.Cause != second {
			t.Error(err)
		}
		// This mutation runs actor 1 in place of actor 0.
		wrong := func(s *[3]bool, c Choice) { s[max(c.Actor, 1)] = true }
		m.Mutation = &Mutation[[3]bool]{
			Offer:  func(s *[3]bool, i int) (string, int) { return m.Offer(*s, i) },
			Access: func(*[3]bool, int) Access { return Access{Unknown: true} },
			Apply:  wrong,
			Bind: func(j *Journal, s *[3]bool) {
				for i := range s {
					TrackPart(j, &s[i])
				}
			},
		}
		_, err = m.Explore(Options{Verify: true, Compact: true})
		if err == nil || !strings.Contains(err.Error(), "different failure") {
			t.Errorf("accepted a wrong mutation: %v", err)
		}
	}
}

// TestVerifyReferenceLimit checks that verification does not blame a
// reduction when only the reference needs more than MaxSteps steps.
func TestVerifyReferenceLimit(t *testing.T) {
	// State 0 leads to 3 directly and through 1 and 2. The short way comes
	// first, so a merged search cuts the long one off at 3.
	m := Machine[int]{Actors: 1,
		Offer: func(s, _ int) (string, int) {
			switch s {
			case 0:
				return "way", 2
			case 6:
				return "", 0
			}
			return "step", 1
		},
		Resume: func(s int, c Choice) int {
			if s == 0 && c.Variant == 0 {
				return 3
			}
			return s + 1
		},
	}
	if _, err := m.Explore(Options{MaxSteps: 4}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Explore(Options{MaxSteps: 4, Verify: true}); err == nil || !strings.Contains(err.Error(), "raise MaxSteps") {
		t.Error(err)
	}
	if _, err := m.Explore(Options{MaxSteps: 6, Verify: true}); err != nil {
		t.Error(err)
	}
}

// TestVerifyStepLimit checks that verification accepts a reduction that
// meets a path over MaxSteps before the violation that the exhaustive
// search found, but not a path that only the reduction has.
func TestVerifyStepLimit(t *testing.T) {
	// Actor 1 takes ten steps if it runs before actor 0. If it runs after,
	// it takes one that is independent of actor 2, so DPOR skips the bug.
	m := Machine[[3]int]{Actors: 3,
		Offer: func(s [3]int, i int) (string, int) {
			if s[i] == 0 || i == 1 && s[1] >= 2 && s[1] < 12 {
				return "step", 1
			}
			return "", 0
		},
		Resume: func(s [3]int, c Choice) [3]int {
			if c.Actor == 1 && s[0] == 0 && s[1] == 0 {
				s[1] = 1
			}
			s[c.Actor]++
			return s
		},
		Access: func(s [3]int, i int) Access {
			if i == 1 && s[0] == 0 {
				return Access{Read: 1, Write: 2}
			}
			return Access{Write: 1 << (i % 2)}
		},
		Check: func(s [3]int) error {
			if s == [3]int{1, 0, 1} {
				return Violation("bug")
			}
			return nil
		},
	}
	_, err := m.Explore(Options{Verify: true, Reduction: ReductionDPOR, MaxSteps: 5})
	if f, ok := err.(*Failure); !ok || f.Cause != PathLimit(5) {
		t.Error(err)
	}
	for name, offer := range map[string]func(*[3]int, int) (string, int){
		"unavailable step": func(*[3]int, int) (string, int) { return "step", 1 },
		"extra step": func(s *[3]int, i int) (string, int) {
			if *s == [3]int{1, 1, 1} {
				return "step", 1
			}
			return m.Offer(*s, i)
		},
	} {
		m.Mutation = &Mutation[[3]int]{
			Offer:  offer,
			Access: func(*[3]int, int) Access { return Access{Unknown: true} },
			Apply:  func(s *[3]int, c Choice) { *s = m.Resume(*s, c) },
			Bind: func(j *Journal, s *[3]int) {
				for i := range s {
					TrackPart(j, &s[i])
				}
			},
		}
		_, err = m.Explore(Options{Verify: true, Compact: true, MaxSteps: 3})
		if err == nil || !strings.Contains(err.Error(), "different failure") || !strings.Contains(err.Error(), "longer than 3") {
			t.Errorf("%s: accepted a wrong mutation: %v", name, err)
		}
	}
}
func TestVerifyKeyPanic(t *testing.T) {
	m := twoWriters()
	m.Representative = func(s [2]int, i int) bool { return i == 0 }
	m.Canonical = func(s [2]int) [2]int {
		if s[1] > 0 {
			panic("skipped key")
		}
		return s
	}
	if st, err := m.Explore(Options{Verify: true, Symmetry: true}); st.Complete || !Has[*PanicFailure](err) {
		t.Fatal(st, err)
	}
}

// Both branches have the same terminal state, but the second takes a detour.
func TestVerifyKeySuccessors(t *testing.T) {
	m := Machine[int]{Actors: 1,
		Offer: func(s, i int) (string, int) {
			if s == 0 {
				return "pick", 2
			}
			if s == 4 {
				return "", 0
			}
			return "step", 1
		},
		Resume: func(s int, c Choice) int {
			switch s {
			case 0:
				return c.Variant + 1
			case 2:
				return 3
			}
			return 4
		},
		Canonical: func(s int) int {
			if s == 2 {
				return 1
			}
			if s == 3 {
				return 4
			}
			return s
		},
	}
	for _, opts := range []Options{{Verify: true}, {Verify: true, Symmetry: true}} {
		if st, err := m.Explore(opts); err == nil || st.Complete {
			t.Errorf("%+v %v", st, err)
		}
	}
}

// A mutation can reach the same failure through a different path.
func TestVerifyFailurePath(t *testing.T) {
	for _, mode := range []string{"prefix", "label", "exact"} {
		t.Run(mode, func(t *testing.T) {
			m := Machine[int]{
				Actors: 1,
				Offer:  func(int, int) (string, int) { return "do", 1 },
				Resume: func(int, Choice) int { return 1 },
				Check: func(s int) error {
					if s == 1 {
						return Violation("bad")
					}
					return nil
				},
				Mutation: &Mutation[int]{
					Offer: func(*int, int) (string, int) {
						if mode == "label" {
							return "wrong", 1
						}
						return "do", 1
					},
					Access: func(*int, int) Access { return Access{} },
					Apply: func(s *int, _ Choice) {
						if *s == 0 && mode == "prefix" {
							*s = 2
						} else {
							*s = 1
						}
					},
					Bind: func(j *Journal, s *int) { TrackPart(j, s) },
				},
			}
			_, err := m.Explore(Options{Compact: true, Verify: true})
			if mode == "exact" {
				if !errors.As(err, new(*Failure)) || strings.Contains(err.Error(), "does not reproduce") {
					t.Fatalf("expected the original failure, got %v", err)
				}
			} else if err == nil || !strings.Contains(err.Error(), "which its path does not reproduce") {
				t.Fatalf("accepted a different path: %v", err)
			}
		})
	}
}

// A probe can call Resume three times per variant without adding to
// Stats.Steps. Stop at each of those boundaries under either reduction.
func TestProbeLimits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const variants = 8
		const steps = variants + 2 // first actor and its child, then its sibling
		calls := 0
		m := Machine[int]{
			Actors: 2,
			Offer: func(s, id int) (string, int) {
				if s&(1<<id) != 0 {
					return "", 0
				}
				if id == 0 {
					return "wide", variants
				}
				return "one", 1
			},
			Resume: func(s int, c Choice) int {
				calls++
				time.Sleep(time.Millisecond)
				return s | (1 << c.Actor)
			},
			Access:       func(int, int) Access { return Access{Probe: true} },
			StorageBytes: func() int64 { return int64(calls) },
		}
		for _, mode := range []Reduction{ReductionDynamicOrder, ReductionPartialOrder} {
			for _, limit := range []int{steps + 1, steps + 2, steps + 3} {
				for _, storage := range []bool{false, true} {
					calls = 0
					o := Options{Reduction: mode}
					var want error
					if storage {
						o.MaxBytes = int64(limit - 1)
						want = ErrStorageLimit
					} else {
						o.TimeLimit = time.Duration(limit) * time.Millisecond
					}
					st, err := m.Explore(o)
					if !errors.Is(err, want) || st.Complete || st.Steps != steps || calls != limit {
						t.Errorf("%v storage %t limit %d: %+v, %v, %d calls", mode, storage, limit, st, err, calls)
					}
				}
			}
			calls = 0
			st, err := m.Explore(Options{Reduction: mode, MaxBytes: 100, TimeLimit: time.Second})
			if err != nil || !st.Complete || st.Steps != steps || calls != steps+3*variants {
				t.Errorf("%v: %+v, %v, %d calls", mode, st, err, calls)
			}
		}
	})
}

type signError float64

func (e signError) Error() string { return fmt.Sprint(math.Signbit(float64(e))) }

type aliasError struct{ a, b *int }

func (e aliasError) Error() string { return fmt.Sprint(e.a == e.b) }

type funcError struct{ fn func() }

func (funcError) Error() string { return "function" }

type stateErrorID int

func (stateErrorID) Error() string { return "failure" }

// A schedule replayed against the same machine must fail for the same
// actor and return the same value even when an Error method omits detail.
func TestVerifyFailureCause(t *testing.T) {
	type state = [2]int
	offer := func(s state, id int) (string, int) {
		if s[0] == 0 && id == 0 {
			return "step", 1
		}
		return "", 0
	}
	pair := func(a, b error) func(state) error {
		return func(s state) error {
			if s[0] == 1 {
				return a
			}
			return b
		}
	}
	for name, cause := range map[string]func(state) error{
		"sentinel":         pair(io.EOF, errors.New("EOF")),
		"wrapped sentinel": pair(fmt.Errorf("check: %w", io.EOF), fmt.Errorf("check: %w", errors.New("EOF"))),
		"zero":             pair(signError(0), signError(math.Copysign(0, -1))),
		"function":         pair(funcError{}, funcError{func() {}}),
		"alias": func(s state) error {
			a, b := 1, 1
			if s[0] == 1 {
				return aliasError{&a, &a}
			}
			return aliasError{&a, &b}
		},
		"deadlock": func(s state) error { return Deadlock(s[0] - 1) },
		"error":    func(s state) error { return stateErrorID(s[0]) },
		"wrapped":  pair(fmt.Errorf("check: %w", stateErrorID(1)), fmt.Errorf("check: %w", stateErrorID(2))),
	} {
		t.Run(name, func(t *testing.T) {
			for _, got := range []int{1, 2} {
				m := Machine[state]{Actors: 2, Offer: offer, Resume: func(state, Choice) state { return state{1} }, Terminal: cause,
					Mutation: &Mutation[state]{
						Offer:  func(s *state, id int) (string, int) { return offer(*s, id) },
						Access: func(*state, int) Access { return Access{} },
						Apply:  func(s *state, c Choice) { s[0] = got },
						Bind:   func(j *Journal, s *state) { TrackPart(j, &s[0]); TrackPart(j, &s[1]) },
					}}
				_, err := m.Explore(Options{Compact: true, Verify: true})
				if got == 1 {
					if _, ok := err.(*Failure); !ok {
						t.Fatalf("matching replay: %v", err)
					}
				} else if err == nil || !strings.Contains(err.Error(), "which its path does not reproduce") {
					t.Fatalf("mutation returned %d: %v", got, err)
				}
			}
		})
	}
}
func TestVerifyInconclusivePanic(t *testing.T) {
	m := twoWriters()
	m.Check = func([2]int) error { panic([1]any{func() {}}) }
	if _, err := m.Explore(Options{Verify: true}); !errors.Is(err, ErrPanicComparison) {
		t.Fatalf("expected inconclusive replay, got %.120v", err)
	}
}
func TestVerifyInconclusiveCause(t *testing.T) {
	fn := func() {}
	for name, makeError := range map[string]func() error{
		"closure": func() error { return funcError{fn} },
		"private": func() error { return errors.New("private") },
		"wrapped": func() error { return fmt.Errorf("check: %w", io.EOF) },
		"pointer": func() error { return &pointerError{1} },
	} {
		t.Run(name, func(t *testing.T) {
			m := twoWriters()
			m.Check = func([2]int) error { return makeError() }
			_, err := m.Explore(Options{Verify: true})
			if !errors.Is(err, errCauseComparison) || !Has[*Failure](err) {
				t.Fatalf("expected inconclusive replay with original failure, got %.120v", err)
			}
		})
	}
}
func TestVerifyMissedGoals(t *testing.T) {
	m := twoWriters()
	m.bind.Goals = []Goal[[2]int]{{"never", func([2]int) bool { return false }}}
	_, err := m.Explore(Options{Verify: true})
	if goals, ok := err.(missedGoals); !ok || !slices.Equal(goals, missedGoals{"never"}) {
		t.Fatal(err)
	}
}

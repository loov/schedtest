package schedtest

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"os/exec"
	"reflect"
	"runtime/debug"
	"strings"
	"testing"

	"github.com/loov/schedtest/native"

	"github.com/loov/schedtest/internal/search"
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

// cyclic wraps itself.
type cyclic struct{}

func (cyclic) Error() string   { return "cyclic" }
func (c cyclic) Unwrap() error { return c }

// cyclicList wraps itself twice.
type cyclicList struct{}

func (cyclicList) Error() string     { return "cyclic list" }
func (c cyclicList) Unwrap() []error { return []error{c, c} }

// coded compares and copies only its own type.
type coded struct{ code int }

func (e coded) Error() string        { return fmt.Sprint("code ", e.code) }
func (e coded) Is(target error) bool { return target.(coded).code == e.code }
func (e coded) As(target any) bool   { *target.(*coded) = e; return true }

// eager claims to match everything.
type eager struct{ error }

func (eager) Is(error) bool   { return true }
func (eager) As(any) bool     { return true }
func (e eager) Unwrap() error { return e.error }

// delegate forwards As to the error it holds and does not unwrap.
type delegate struct{ inner error }

func (e delegate) Error() string      { return "delegate: " + e.inner.Error() }
func (e delegate) As(target any) bool { return errors.As(e.inner, target) }

// TestFindZero checks that find accepts a zero value that an As method
// sets, and still skips an As method that sets nothing.
func TestFindZero(t *testing.T) {
	if v, ok := search.Find[Deadlock](delegate{Deadlock(0)}); !ok || v != 0 {
		t.Errorf("Deadlock(0): %v %v", v, ok)
	}
	if v, ok := search.Find[ProgressError](delegate{ProgressError{}}); !ok || v != (ProgressError{}) {
		t.Errorf("ProgressError{}: %v %v", v, ok)
	}
	if v, ok := search.Find[Violation](delegate{Violation("")}); !ok || v != "" {
		t.Errorf("Violation(\"\"): %q %v", v, ok)
	}
	if search.Has[Deadlock](eager{io.EOF}) || search.Has[ProgressError](eager{io.EOF}) || search.Has[Violation](eager{io.EOF}) {
		t.Error("found a value that As did not set")
	}
	// The same failure matches itself.
	m := search.Machine[int]{Actors: 2,
		Offer: func(s int, _ int) (string, int) {
			if s == 0 {
				return "x", 1
			}
			return "", 0
		},
		Resume:   func(int, Choice) int { return 1 },
		Site:     func(int, int) string { return "site" },
		Terminal: func(int) error { return delegate{Deadlock(0)} },
	}
	_, err := m.Explore(Options{})
	if f, ok := errors.AsType[*Failure](err); !ok || !f.Matches(err) {
		t.Errorf("failure does not match itself: %v", err)
	}
}

// TestSoundErrors checks that the search returns an error it can work with
// unchanged, even if the error panics when it meets other types.
func TestSoundErrors(t *testing.T) {
	for _, tt := range []struct {
		err       error
		signature string
	}{
		{coded{3}, "schedtest.coded code 3"},
		{fmt.Errorf("wrapped: %w", coded{3}), "*fmt.wrapError wrapped: code 3"},
		{errors.Join(coded{3}, Violation("x")), "schedtest.Violation x"},
		{eager{io.EOF}, "schedtest.eager EOF"},
	} {
		m := twoWriters()
		m.Site = func([2]int, int) string { return "site" }
		m.Check = func([2]int) error { return tt.err }
		_, err := m.Explore(Options{})
		f, ok := err.(*Failure)
		if !ok || f.Cause != tt.err {
			t.Errorf("%v: got %v", tt.err, err)
			continue
		}
		if got := search.FailureSignature(f.Cause); got != tt.signature {
			t.Errorf("%v: signature %q", tt.err, got)
		}
	}
	for _, bad := range []error{cyclic{}, cyclicList{}} {
		m := twoWriters()
		m.Check = func([2]int) error { return bad }
		_, err := m.Explore(Options{})
		if _, ok := err.(*Failure); !ok || !errors.Is(err, bad) || errors.Is(err, fs.ErrClosed) {
			t.Errorf("%v: got %v", bad, err)
		}
	}
	// A saved failure names the type of the original error.
	var none *fs.PathError
	if got, want := search.FailureSignature(search.Sound(none)), "*fs.PathError <nil>"; got != want {
		t.Errorf("signature %q, want %q", got, want)
	}
	// The outer error must not hide the nil below it.
	if _, ok := search.Sound(eager{none}).(*search.BrokenError); !ok {
		t.Error("missed a nil pointer below an error that matches everything")
	}
}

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
		explore := func(setup func(*native.Scheduler)) func(Options) (Stats, error) {
			return func(o Options) (Stats, error) { return native.ExploreScheduler(t, setup, o) }
		}
		machine := func(edit func(*search.Machine[[2]int])) func(Options) (Stats, error) {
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
			{"actor panic", true, explore(func(r *native.Scheduler) { r.Go(func(a *Actor) { a.Step("x"); panic(bad) }) }), Options{}},
			{"native check", false, explore(func(r *native.Scheduler) {
				r.Go(func(a *Actor) { a.Step("x") })
				r.Check = func() error { return bad }
			}), Options{}},
			{"blocked", false, explore(func(r *native.Scheduler) {
				r.Go(func(a *Actor) { a.Await("x", func() int { return 0 }) })
				r.Blocked = func() error { return bad }
			}), Options{}},
			{"stop panic", true, explore(func(r *native.Scheduler) { r.Stop = func() { panic(bad) } }), Options{}},
			{"resume panic", true, machine(func(m *search.Machine[[2]int]) {
				m.Resume = func([2]int, Choice) [2]int { panic(bad) }
			}), Options{}},
			{"check panic", true, machine(func(m *search.Machine[[2]int]) { m.Check = panics }), Options{}},
			{"check", false, machine(func(m *search.Machine[[2]int]) { m.Check = returns }), Options{}},
			{"terminal", false, machine(func(m *search.Machine[[2]int]) { m.Terminal = returns }), Options{}},
			{"checkpoint", false, machine(func(m *search.Machine[[2]int]) { m.Check = returns }), Options{Checkpoint: &Checkpoint{ID: "x"}}},
			{"workers", false, machine(func(m *search.Machine[[2]int]) { m.Check = returns }), Options{Workers: 2}},
			{"storage", false, machine(func(m *search.Machine[[2]int]) {
				m.Check = returns
				m.StorageBytes = func() int64 { return 0 }
			}), Options{MaxBytes: 1}},
			{"verify", false, machine(func(m *search.Machine[[2]int]) { m.Check = returns }), Options{Verify: true}},
			{"verify panic", true, machine(func(m *search.Machine[[2]int]) { m.Check = panics }), Options{Verify: true}},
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
				search.FailureSignature(f.Cause)
				tt.o.Schedule, tt.o.Checkpoint = search.Schedule(f.Reproducer()), nil
				if _, again := tt.explore(tt.o); f.Matches(again) != tt.panics {
					t.Errorf("replay: %v", again)
				}
			})
		}
		if f := (&Failure{Cause: Violation("x")}); f.Matches(bad) {
			t.Errorf("%s: matches a violation", name)
		}
		// A caller can build a Failure around any error.
		f, raw := &Failure{Cause: Violation("x")}, &Failure{Cause: errors.Join(bad, Violation("x"))}
		raw.Matches(f)
		f.Matches(raw)
		if (&Failure{Cause: bad}).Matches(&Failure{Cause: bad}) {
			t.Errorf("%s: an error that is no model failure matches", name)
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
	m = search.Machine[[2]int]{Actors: 2, Site: m.Site,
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
	if _, err := search.MinimizeInputs(1, func(int) []int { return nil }, func(int) error { return bad }); err == nil {
		t.Error("lost the error")
	}
	// A nil *Failure is not a failure.
	none := func(int) error { return (*Failure)(nil) }
	if x, _ := search.MinimizeInputs(1, func(int) []int { return []int{0} }, none); x != 1 {
		t.Error("minimized without a failure")
	}
	if (&Failure{Cause: Violation("x")}).Matches(none(1)) {
		t.Error("matches a nil failure")
	}
	mutation := SourceMutation{"source_mutation_test.go", "want !=" + " 41", "want != 42"}
	if _, err := mutation.Run(func(ModelConfig) (Stats, error) { return Stats{}, bad }); err == nil {
		t.Error("lost the error")
	}
	if r, err := mutation.Run(func(ModelConfig) (Stats, error) { return Stats{}, none(1) }); r.Failure != nil || err == nil {
		t.Error("detected a nil failure")
	}
}

func TestBrokenSibling(t *testing.T) {
	for _, name := range []string{"Unwrap", "Is", "As"} {
		bad := errors.Join(brokenMethod{name}.wrapped(), Violation("x"))
		e := search.Sound(bad)
		if !search.Has[Violation](bad) || !search.Wraps(e, Violation("x")) || !errors.Is(e, Violation("x")) || !errors.As(e, new(Violation)) {
			t.Error(name, e)
		}
	}
}

type cyclicSlice []int

func (c cyclicSlice) Error() string { return "cycle" }
func (c cyclicSlice) Unwrap() error { return c }

type cyclicSlices []int

func (c cyclicSlices) Error() string   { return "cycles" }
func (c cyclicSlices) Unwrap() []error { return []error{c, c} }
func TestCyclicSibling(t *testing.T) {
	for _, first := range []error{cyclic{}, cyclicList{}, cyclicSlice{1}, cyclicSlices{1}, errors.Join(cyclic{}, cyclicList{})} {
		bad := errors.Join(first, errors.Join(Violation("x")))
		e := search.Sound(bad)
		f := &Failure{Cause: e}
		if !search.Has[Violation](bad) || !search.Wraps(e, Violation("x")) || !errors.Is(e, Violation("x")) || !errors.As(e, new(Violation)) || !f.Matches(f) {
			t.Errorf("lost violation after %T", first)
		}
	}
	shared := errors.New("shared")
	both := errors.Join(shared, shared)
	if search.Sound(both) != both {
		t.Fatal("shared sibling mistaken for cycle")
	}
}

// A cyclic Join calls itself in Error. Keep a regression from taking
// down the whole test process, both when reporting a panic and a check.
func TestCyclicJoin(t *testing.T) {
	kind := os.Getenv("SCHEDTEST_JOIN_CHILD")
	if kind == "" {
		for _, k := range []string{"panic", "check", "nested", "key", "history"} {
			cmd := exec.Command(os.Args[0], "-test.run=^TestCyclicJoin$", "-test.timeout=20s")
			cmd.Env = append(os.Environ(), "SCHEDTEST_JOIN_CHILD="+k)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Errorf("%s: %v\n%.400s", k, err, out)
			}
		}
		return
	}
	debug.SetMaxStack(512 << 10)
	if kind == "history" {
		m := map[string]any{}
		m["self"] = m
		row := []any{nil}
		row[0] = row
		for _, input := range []any{m, row, &m} {
			_, err := Linearize(0, []Operation[any, int]{{1, 2, input, 1}}, func(int, any) (int, int) { return 0, 0 })
			if !search.Has[Violation](err) || !strings.Contains(err.Error(), "containing a cycle") {
				t.Fatalf("expected a violation with cycle information, got %v", err)
			}
		}
		return
	}
	j := errors.Join(io.EOF)
	j.(interface{ Unwrap() []error }).Unwrap()[0] = j
	m := twoWriters()
	m.Check = func([2]int) error {
		switch kind {
		case "panic":
			panic(j)
		case "nested":
			panic([]any{j})
		case "key":
			panic(map[error]int{j: 1})
		}
		return j
	}
	_, failure := m.Explore(Options{})
	if failure == nil || !strings.Contains(failure.Error(), "containing a cycle") {
		t.Fatalf("expected a cycle report, got %v", failure)
	}
}

type cyclicFloat float64

func (cyclicFloat) Error() string   { return "nan" }
func (e cyclicFloat) Unwrap() error { return e }

type errorList []error

func (errorList) Error() string     { return "list" }
func (e errorList) Unwrap() []error { return e }

func TestCyclicListSibling(t *testing.T) {
	cycle := make(errorList, 1)
	cycle[0] = cycle
	last := errorList{Violation("x")}
	for _, first := range []error{cycle, cyclicSlice{1}, cyclicSlices{1}, cyclicFloat(math.NaN())} {
		for _, bad := range []error{errors.Join(first, last), errorList{first, last}} {
			e := search.Sound(bad)
			if !search.Has[Violation](bad) || !search.Wraps(e, Violation("x")) || !errors.Is(e, Violation("x")) || !errors.As(e, new(Violation)) {
				t.Errorf("lost violation after %T in %T", first, bad)
			}
		}
	}
}

type cyclicMap map[int]error

func (cyclicMap) Error() string   { return "map" }
func (m cyclicMap) Unwrap() error { return m[0] }

func TestWideErrorSiblings(t *testing.T) {
	m := cyclicMap{}
	m[0] = m
	for _, first := range []error{m, cyclicFloat(math.NaN())} {
		list := []error{first}
		for range 100 {
			list = append(list, io.EOF)
		}
		list = append(list, fmt.Errorf("last: %w", Violation("x")))
		e := search.Sound(errors.Join(list...))
		if !errors.Is(e, Violation("x")) || !search.Has[Violation](e) {
			t.Errorf("lost last sibling after %T", first)
		}
	}
}

type mapErrors map[int]error

func (mapErrors) Error() string     { return "errors" }
func (m mapErrors) Unwrap() []error { return []error{cyclicMap(m)} }

func TestMapErrorMethods(t *testing.T) {
	m := mapErrors{0: Violation("x")}
	if !search.Has[Violation](m) || !errors.Is(search.Sound(m), Violation("x")) {
		t.Fatal("lost the error returned by the second map type")
	}
	m[0] = m
	if _, broken := search.Sound(m).(*search.BrokenError); !broken || search.Has[Violation](m) {
		t.Fatal("missed a cycle through both map types")
	}
}

// These wrappers change the zero sign before returning the leaf error.
// The cycle detector must distinguish the two calls of Unwrap.
type signedWrap float64

func (e signedWrap) Error() string { return "signed" }
func (e signedWrap) Unwrap() error {
	if math.Signbit(float64(e)) {
		return Violation("leaf")
	}
	return signedWrap(math.Copysign(0, -1))
}

type boxedSign struct{ key [1]any }

func (e boxedSign) Error() string { return "boxed" }
func (e boxedSign) Unwrap() []error {
	if math.Signbit(imag(e.key[0].(complex128))) {
		return []error{Violation("leaf")}
	}
	e.key[0] = complex(0, math.Copysign(0, -1))
	return []error{e}
}

func TestSignedErrorCycle(t *testing.T) {
	leaf := Violation("leaf")
	for _, err := range []error{signedWrap(0), boxedSign{[1]any{complex128(0)}}} {
		if !errors.Is(err, leaf) || !errors.Is(search.Sound(err), leaf) || !search.Wraps(err, leaf) || !search.Has[Violation](err) {
			t.Errorf("%T lost its leaf", err)
		}
		if !errors.Is(search.Sound(errors.Join(cyclic{}, err)), leaf) {
			t.Errorf("%T lost its leaf after a cycle", err)
		}
	}
}

// invent claims to be any requested pointer to T, even when it has no
// such error to return. An As method can do this for private types too.
type invent[T any] struct{}

func (invent[T]) Error() string { return "failed check" }
func (invent[T]) As(target any) bool {
	v := reflect.ValueOf(target).Elem()
	if v.Type() != reflect.TypeFor[*T]() {
		return false
	}
	v.Set(reflect.New(v.Type().Elem()))
	return true
}

func TestPrivateSearchErrors(t *testing.T) {
	for _, err := range []error{invent[search.PlanError]{}, invent[search.Asymmetry]{}} {
		for _, cause := range []error{err, fmt.Errorf("wrapped: %w", err), errors.Join(err, io.EOF)} {
			for _, symmetry := range []bool{false, true} {
				m := chainMachine()
				m.Canonical = func(s int) int { return s }
				checks := 0
				m.Check = func(s int) error {
					if s == 1 {
						checks++
						if checks < 5 { // bound retries on a regression
							return cause
						}
					}
					return nil
				}
				st, got := m.Explore(Options{Symmetry: symmetry})
				f, ok := got.(*Failure)
				if !ok || f.Cause != cause || st.Complete || len(f.Reproducer()) != 1 {
					t.Errorf("%T, %T, symmetry=%v: %d checks, got %T %v", err, cause, symmetry, checks, got, got)
				}
			}
		}
	}
	plan := new(search.PlanError)
	if !search.PlanIssue(fmt.Errorf("plan: %w", plan)) || !search.Has[*search.Asymmetry](errors.Join(io.EOF, new(search.Asymmetry))) {
		t.Error("missed a wrapped internal error")
	}
}

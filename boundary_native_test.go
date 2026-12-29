package schedtest

import (
	"runtime"
	"testing"
)

func TestNativeScalarPanicPayload(t *testing.T) {
	type code int
	type other int
	const text = "invariant failed: oops"
	for _, tt := range []struct {
		want, got any
		match     bool
	}{
		{code(1), code(1), true},
		{code(1), other(1), false},
		{code(1), 1, false},
		{code(1), code(2), false},
		{uint8(7), int8(7), false},
		{text, text, true},
		{text, Violation(text), false},
		{false, false, true},
		{false, true, false},
		{nil, nil, false},
	} {
		for _, origin := range []panicOrigin{actorPanic, callbackPanic, cleanupPanic} {
			// A normalized payload or matching diagnostic is insufficient.
			actual := &panicFailure{origin: origin, raw: tt.got, payload: tt.want, message: text}
			if matchesNativePanic(projection[any]{Panic: tt.want}, actual) != (tt.match && origin == actorPanic) {
				t.Errorf("origin %d, want %T(%v), got %T(%v)", origin, tt.want, tt.want, tt.got, tt.got)
			}
		}
	}
}

func TestNativeAssertionPayload(t *testing.T) {
	plan := nativeProjection{Assertion: "step.go:5 worker: "}
	want := Violation("step.go:5 worker: value 7")
	for _, tt := range []struct {
		origin panicOrigin
		value  any
		match  bool
	}{
		{actorAssertion, Violation("value 7"), true},
		{actorAssertion, Violation("value 8"), false},
		{actorPanic, "value 7", false},
		{actorPanic, want, false},
		{cleanupPanic, Violation("value 7"), false},
		{callbackPanic, Violation("value 7"), false},
	} {
		native := &panicFailure{origin: tt.origin, payload: tt.value}
		if got := plan.matchesAssertion(want, native); got != tt.match {
			t.Errorf("origin %d, payload %T(%v): got %t", tt.origin, tt.value, tt.value, got)
		}
	}
	if plan.matchesAssertion(want, want) || plan.matchesAssertion(want, nil) {
		t.Fatal("matched without an actor assertion")
	}
}

func TestNativeNilPanicPayload(t *testing.T) {
	plan := projection[any]{NilPanic: true}
	for _, origin := range []panicOrigin{actorPanic, callbackPanic, cleanupPanic} {
		for _, raw := range []any{nil, (*runtime.PanicNilError)(nil), new(runtime.PanicNilError), new(runtime.PanicNilError).Error()} {
			actual := &panicFailure{origin: origin, raw: raw}
			p, _ := raw.(*runtime.PanicNilError)
			if matchesNativePanic(plan, actual) != (origin == actorPanic && p != nil) {
				t.Errorf("origin %d, payload %#v", origin, raw)
			}
		}
	}
}

func TestNativeAssertionOrigin(t *testing.T) {
	const value = Violation("oops")
	var failures [2]error
	for i, body := range []func(*Actor){
		func(a *Actor) { a.Fatal("oops") },
		func(*Actor) { panic(value) },
	} {
		_, err := search(t, func(r *Scheduler) { r.Go(body) }, Options{})
		failures[i] = err
		if got := (nativeProjection{Assertion: "site: "}).matchesAssertion("site: oops", err); got != (i == 0) {
			t.Errorf("actor %d assertion match %t", i, got)
		}
		if got := matchesNativePanic(projection[any]{Panic: value}, err); got != (i == 1) {
			t.Errorf("actor %d panic match %t", i, got)
		}
		if got, _ := sameOutcome(value, err); got {
			t.Errorf("actor %d matched invariant", i)
		}
	}
	for i, err := range failures {
		f, _ := find[*Failure](err)
		if same, _ := sameOutcome(f.Cause, failures[1-i]); same || f.Matches(failures[1-i]) {
			t.Errorf("failure %d matched the other origin", i)
		}
	}
}

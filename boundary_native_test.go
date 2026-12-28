package schedtest

import "testing"

func TestNativeAssertionPayload(t *testing.T) {
	plan := nativeProjection{Assertion: "step.go:5 worker: "}
	want := Violation("step.go:5 worker: value 7")
	for _, tt := range []struct {
		origin panicOrigin
		value  any
		match  bool
	}{
		{actorPanic, Violation("value 7"), true},
		{actorPanic, Violation("value 8"), false},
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

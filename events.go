package schedtest

import (
	"fmt"
	"strings"
	"time"
)

// Choice identifies one scheduled operation. Actor is the zero-based
// registration index, or -1 for a clock advance of Delay.
type Choice struct {
	Actor   int
	Label   string
	Variant int
	Delay   time.Duration
}

// String formats a clock advance or the actor, label and variant of a
// scheduled step.
func (c Choice) String() string {
	if c.Actor < 0 {
		return "elapse " + c.Delay.String()
	}
	return fmt.Sprintf("%d:%s/%d", c.Actor, c.Label, c.Variant)
}

// Deadlock identifies an unfinished actor with no possible next step.
type Deadlock int

// Error identifies the actor that could not proceed.
func (d Deadlock) Error() string { return fmt.Sprintf("deadlock: actor %d is blocked", int(d)) }

// Fault is a runtime failure with a stable location and message. A
// shorter schedule must reproduce both to count as the same failure.
type Fault string

// Error returns the recorded runtime failure with its location.
func (f Fault) Error() string { return string(f) }

// Limitation reports that the model could not run a path: the scenario
// reached Go behavior the interpreter does not model, exceeded one of its
// limits, or hit an internal error. It says nothing about the code under
// test, so it is never minimized or matched as a reproducible failure.
// Its text starts with "model:".
type Limitation string

// Error returns the limitation with its location.
func (l Limitation) Error() string { return string(l) }

// Violation describes a failed invariant. Generated checks include the
// source location and expression. Other violations, such as Actor.Fatal
// or a linearizability check, hold a message. A failed contract starts
// with its kind, such as "requires failed at".
//
// Actor.Fatal("boom") reads "invariant failed: boom" in the native
// runner, after "actor 0: panic: ", and "invariant failed at x_test.go:12
// fn: boom" in the interpreter, which knows the call site. Saved failure
// files record that text, so it stays.
type Violation string

// contractFailure reports whether message starts like a violation of a
// contract other than an invariant.
func contractFailure(message string) bool {
	for _, kind := range []string{"requires", "ensures", "assert", "lock order"} {
		if rest, ok := strings.CutPrefix(message, kind); ok && strings.HasPrefix(rest, " failed at ") {
			return true
		}
	}
	return strings.HasPrefix(message, directiveWait)
}

// directiveWait starts the violation of a directive that waits forever.
const directiveWait = "contract blocked at "

// Error reports the invariant or contract that failed, at its location
// when the violation starts with one.
func (v Violation) Error() string {
	if contractFailure(string(v)) {
		return string(v)
	}
	if loc := sourceLocation.FindStringIndex(string(v)); loc != nil && loc[0] == 0 {
		return "invariant failed at " + string(v)
	}
	return "invariant failed: " + string(v)
}

// violationReason recovers the violation from a message produced by
// Violation.Error, such as a native panic.
func violationReason(message string) (string, bool) {
	if contractFailure(message) {
		return message, true
	}
	if reason, ok := strings.CutPrefix(message, "invariant failed at "); ok {
		return reason, true
	}
	return strings.CutPrefix(message, "invariant failed: ")
}

// WaitEdge links a blocked actor to a synchronization object. AcquiredBy
// is the last observed acquirer of a held mutex, or -1 if unknown. Go
// allows another goroutine to unlock it. A WaitEdge built by hand must
// set AcquiredBy to -1, since the zero value names actor 0.
type WaitEdge struct {
	Actor               int
	Resource, Operation string
	Reason              string
	AcquiredBy          int
	Since, LastNotify   int
}

// String describes the blocked operation and any known owner or notification
// history.
func (e WaitEdge) String() string {
	text := fmt.Sprintf("actor %d → %s %s", e.Actor, e.Operation, e.Resource)
	if e.Reason != "" {
		text += " (" + e.Reason + ")"
	}
	if e.AcquiredBy >= 0 {
		text += fmt.Sprintf(" → last acquired by actor %d", e.AcquiredBy)
	}
	if e.Since != 0 {
		text += fmt.Sprintf(" since step %d", e.Since)
		if e.LastNotify < e.Since {
			text += " (no signal or broadcast since wait)"
		} else {
			text += fmt.Sprintf(" (last notification at step %d)", e.LastNotify)
		}
	}
	return text
}

// Event is one step in the diagnostic replay. Site describes the
// selected frame immediately before the operation.
type Event struct {
	Step    int
	Choice  Choice
	Site    string
	Changes []Change
	Sync    []string
	Causes  []int // earlier actor steps, observed writes and wakeups
}

// Change records how a field differed at the end of one step.
type Change struct{ Field, Before, After string }

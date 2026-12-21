package schedtest

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/loov/schedtest/internal/command"
)

// reportRun writes a separate failure file for each failing test so packages
// can run concurrently under the CLI.
func reportRun(t testing.TB, o Options, st Stats, err error) {
	dir := os.Getenv("SCHEDTEST_REPORT_DIR")
	if dir == "" {
		return
	}
	t.Helper()
	t.Logf("schedtest: %d states, %d paths, %d steps, complete %v", st.States, st.Runs, st.Steps, st.Complete)
	if o.PreemptionBound != nil {
		t.Logf("schedtest: preemption bound %d, complete within bound %v", *o.PreemptionBound, st.BoundComplete)
	}
	if o.Profile != nil {
		t.Logf("schedtest native: %+v", *o.Profile)
	}
	f, ok := errors.AsType[*Failure](err)
	if !ok || f.Reproducer() == nil {
		if err != nil {
			t.Log("schedtest: no replayable schedule for this failure")
		}
		return
	}
	cwd, e := os.Getwd()
	if e != nil {
		t.Error(e)
		return
	}
	file, e := os.CreateTemp(dir, "failure-*.json")
	if e != nil {
		t.Error(e)
		return
	}
	defer func() {
		if e := file.Close(); e != nil {
			t.Error(e)
		}
	}()
	cause, old := failureSignature(f.Cause), oldSignature(f.Cause)
	if f.script != nil {
		cause = f.script.context + ": " + cause
		old = f.script.context + ": " + old
	}
	if e = json.NewEncoder(file).Encode(command.Record{Package: cwd, Test: t.Name(), Schedule: Schedule(f.Reproducer()), Cause: cause, OldCause: old}); e != nil {
		t.Error(e)
	}
}

// oldSignature is the cause recorded before failureSignature dropped
// wrapped detail and deadlocked actors. Failure files saved then hold it,
// with the error text of that release. A violation always read "invariant
// failed at", a native deadlock named the last step with "at", a stopped
// progress path did not mention stuttering, and model limitations were
// faults. testdata/oldformat in cmd/schedtest holds
// records from that release.
func oldSignature(err error) string {
	text := err.Error()
	if p, ok := errors.AsType[*panicFailure](err); ok {
		text = strings.TrimSuffix(text, "\n"+p.stack)
		// Actor.Fatal panics with the violation's text.
		text = strings.Replace(text, "panic: invariant failed: ", "panic: invariant failed at ", 1)
	}
	if v, ok := errors.AsType[Violation](err); ok {
		text = strings.Replace(text, v.Error(), "invariant failed at "+string(v), 1)
	}
	if d, ok := errors.AsType[Deadlock](err); ok {
		blocked := d.Error()
		text = strings.Replace(text, blocked+" in a native wait before its first step", blocked+` at ""`, 1)
		text = strings.Replace(text, blocked+" in a native wait after ", blocked+" at ", 1)
	}
	if p, ok := errors.AsType[ProgressError](err); ok && p.CycleStart < 0 {
		text = strings.Replace(text, p.Error(), "eventual condition unmet at terminal state", 1)
	}
	name := fmt.Sprintf("%T", err)
	if name == fmt.Sprintf("%T", Limitation("")) {
		name = fmt.Sprintf("%T", Fault(""))
	}
	return name + " " + text
}

// commandOptions applies the command's replay schedule unless the test
// chose one and enables native profiling for command reports.
func (o *Options) commandOptions(native bool) {
	if os.Getenv("SCHEDTEST_REPORT_DIR") == "" {
		return
	}
	if o.Schedule == "" {
		o.Schedule = *replayFlag
	}
	if native && o.Profile == nil {
		o.Profile = new(Profile)
	}
}

// minimizing reports whether the command requested a shorter reproducer.
func minimizing() bool {
	return os.Getenv("SCHEDTEST_REPORT_DIR") != "" && os.Getenv("SCHEDTEST_MINIMIZE") == "1"
}

// panicFailure keeps the panic message separate from the stack so retries can
// compare messages. value holds the panic value if it is an error. misuse
// marks a panic with a misuse value.
type panicFailure struct {
	message, stack string
	value          error
	misuse         bool
}

// Error includes the stack captured in the panicking goroutine.
func (p *panicFailure) Error() string { return p.message + "\n" + p.stack }

// Unwrap exposes the panic value, such as the Violation of Actor.Fatal.
func (p *panicFailure) Unwrap() error { return p.value }

// brokenError stands in for an error whose own methods panic, such as a nil
// pointer in an error interface. The search inspects errors outside any
// recover, where the panic would end the test binary without a report.
type brokenError struct{ err error }

// sound returns err, or a stand-in if one of its methods panics.
func sound(err error) (safe error) {
	if err == nil {
		return nil
	}
	defer func() {
		if recover() != nil {
			safe = &brokenError{err}
		}
	}()
	// No error matches these, so the walks reach every method.
	errors.Is(err, new(brokenError))
	errors.As(err, new(*brokenError))
	_ = err.Error()
	return err
}

// Error formats the original error.
func (b *brokenError) Error() string { return valueText(b.err) }

// Is matches the original error until one of its methods panics.
func (b *brokenError) Is(target error) (ok bool) {
	defer func() { _ = recover() }()
	return errors.Is(b.err, target)
}

// As matches the original error until one of its methods panics.
func (b *brokenError) As(target any) (ok bool) {
	defer func() { _ = recover() }()
	return errors.As(b.err, target)
}

// valueText formats v like %v. fmt reports a panic in v's methods as text,
// but panics itself if the panic value cannot be formatted either.
func valueText(v any) (text string) {
	defer func() {
		if recover() != nil {
			text = fmt.Sprintf("%T that cannot be formatted", v)
		}
	}()
	return fmt.Sprint(v)
}

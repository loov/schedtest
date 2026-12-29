package schedtest

import (
	"flag"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/loov/schedtest/internal/command"
)

func (m *Machine[S]) scheduling() command.Scheduling {
	if m.model == nil {
		return m.execution.scheduling()
	}
	if m.model.sharedMemory {
		return command.SharedMemory
	}
	return command.Model
}

// reportRun writes a separate failure file for each failing test so packages
// can run concurrently under the CLI.
func reportRun(t testing.TB, scheduling command.Scheduling, o Options, st Stats, err error) {
	if st.SymmetryDropped != "" {
		t.Helper()
		t.Logf("schedtest: symmetry dropped: %s", st.SymmetryDropped)
	}
	dir := command.Current.Reports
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
	f, ok := searchFailure(err)
	if !ok || f.Reproducer() == nil {
		if err != nil {
			t.Log("schedtest: no replayable schedule for this failure")
		}
		return
	}
	// A worker knows the fuzz target but not the corpus name that go
	// test will assign to the input after minimization.
	if worker := flag.Lookup("test.fuzzworker"); worker != nil {
		if value, ok := worker.Value.(flag.Getter); ok && value.Get() == true {
			t.Log("schedtest: no schedule saved during active fuzzing; rerun explore with -run for the failing corpus entry")
			return
		}
	}
	var prefix string
	if f.script != nil {
		prefix = f.script.context + ": "
	}
	r := command.Record{Scheduling: scheduling, Package: startDir, Test: t.Name(), Schedule: Schedule(f.Reproducer()), Cause: prefix + failureSignature(f.Cause)}
	if p, ok := find[*panicFailure](f.Cause); ok {
		typ, err := recordedType(reflect.TypeOf(p.raw))
		if err != nil {
			t.Errorf("schedtest: cannot identify the panic type for replay: %v", err)
			return
		}
		r.PanicType = typ
	} else if p, ok := find[modelPanic](f.Cause); ok {
		r.PanicType = p.typ
	}
	if command.Current.Legacy {
		r.OldCause = prefix + oldSignature(f.Cause)
	}
	switch t.(type) {
	case *testing.B:
		r.Benchmark = true
	case *testing.T, *testing.F:
	default:
		// A testing.TB wrapper still reports the benchmark's full name.
		r.Benchmark = strings.HasPrefix(r.Test, "Benchmark")
	}
	if f.Shorter != nil && f.requested != nil {
		r.Requested = Schedule(f.requested)
	}
	if e := r.Report(dir); e != nil {
		t.Error(e)
	}
}

// recordedType keeps the type used by samePanicType across test binaries.
// Use import paths even inside unnamed types. Two packages can declare
// types with the same package name and the same type name.
func recordedType(t reflect.Type) (string, error) {
	var err error
	names := make(map[reflect.Type]string)
	key := describeType(t, func(t reflect.Type) string {
		if name, ok := names[t]; ok {
			return name
		}
		name := t.PkgPath() + "." + t.Name()
		if err == nil && mayBeLocal(t) {
			var extra string
			extra, err = localTypeKey(t)
			name += extra
		}
		names[t] = name
		return name
	})
	return key, err
}

// describeType includes the identity of every named component, even
// inside anonymous fields and function signatures.
func describeType(t reflect.Type, named func(reflect.Type) string) string {
	if t == nil {
		return "<nil>"
	}
	if name := t.Name(); name != "" {
		if t.PkgPath() != "" {
			return named(t)
		}
		return name
	}
	describe := func(t reflect.Type) string { return describeType(t, named) }
	var b strings.Builder
	switch t.Kind() {
	case reflect.Pointer:
		return "*" + describe(t.Elem())
	case reflect.Slice:
		return "[]" + describe(t.Elem())
	case reflect.Array:
		return fmt.Sprintf("[%d]%s", t.Len(), describe(t.Elem()))
	case reflect.Chan:
		return t.ChanDir().String() + "(" + describe(t.Elem()) + ")"
	case reflect.Map:
		return "map[" + describe(t.Key()) + "]" + describe(t.Elem())
	case reflect.Struct:
		b.WriteString("struct{")
		for f := range t.Fields() {
			fmt.Fprintf(&b, "%s.%s %t %s %q;", f.PkgPath, f.Name, f.Anonymous, describe(f.Type), f.Tag)
		}
		b.WriteByte('}')
	case reflect.Interface:
		b.WriteString("interface{")
		for m := range t.Methods() {
			fmt.Fprintf(&b, "%s.%s %s;", m.PkgPath, m.Name, describe(m.Type))
		}
		b.WriteByte('}')
	case reflect.Func:
		b.WriteString("func(")
		for i := range t.NumIn() {
			if t.IsVariadic() && i == t.NumIn()-1 {
				b.WriteString("...")
			}
			b.WriteString(describe(t.In(i)) + ",")
		}
		b.WriteString(")(")
		for i := range t.NumOut() {
			b.WriteString(describe(t.Out(i)) + ",")
		}
		b.WriteByte(')')
	}
	return b.String()
}

// oldSignature is the cause recorded before failureSignature dropped
// wrapped detail and deadlocked actors. Failure files saved then hold it,
// with the error text of that release. A violation always read "invariant
// failed at", a native deadlock named the last step with "at", a stopped
// progress path did not mention stuttering, and model limitations were
// faults. testdata/oldformat in cmd/schedtest holds
// records from that release.
//
// That release had no contracts. A failed contract gets the cause of the
// later release that recorded the violation alone, before its text started
// with the kind of contract.
func oldSignature(err error) string {
	if p, ok := err.(modelPanic); ok { //nolint:errorlint // Only the top-level type appears in the old record.
		err = p.Fault
	}
	if v, ok := find[Violation](err); ok {
		if strings.HasPrefix(string(v), directiveWait) {
			return failureSignature(v)
		}
		if contractFailure(string(v)) {
			_, rest, _ := strings.Cut(string(v), " failed at ")
			return fmt.Sprintf("%T %s", v, rest)
		}
	}
	text := err.Error()
	if p, ok := find[*panicFailure](err); ok {
		text = strings.TrimSuffix(text, "\n"+p.stack)
		// Actor.Fatal panics with the violation's text.
		text = strings.Replace(text, "panic: invariant failed: ", "panic: invariant failed at ", 1)
	}
	if v, ok := find[Violation](err); ok {
		text = strings.Replace(text, v.Error(), "invariant failed at "+string(v), 1)
	}
	if d, ok := find[Deadlock](err); ok {
		blocked := d.Error()
		text = strings.Replace(text, blocked+" in a native wait before its first step", blocked+` at ""`, 1)
		text = strings.Replace(text, blocked+" in a native wait after ", blocked+" at ", 1)
	}
	if p, ok := find[ProgressError](err); ok && p.CycleStart < 0 {
		text = strings.Replace(text, p.Error(), "eventual condition unmet at terminal state", 1)
	}
	name := signatureType(err)
	if name == fmt.Sprintf("%T", Limitation("")) {
		name = fmt.Sprintf("%T", Fault(""))
	}
	return name + " " + text
}

// profileNative enables native profiling for command reports.
func (o *Options) profileNative() {
	if command.Current.Reports != "" && o.Profile == nil {
		o.Profile = new(Profile)
	}
}

// minimizing reports whether the command requested a shorter reproducer.
func minimizing() bool {
	return command.Current.Reports != "" && command.Current.Minimize
}

// A schedule can repeat a Trace call when the caller supplies it.
// A replay never runs a reduction callback.
type callbackKind uint8

const (
	noCallback callbackKind = iota
	traceCallback
	reductionCallback
)

// panicOrigin distinguishes ordinary callbacks, actor execution and the
// defers run by cancelling an unfinished native path.
type panicOrigin uint8

const (
	callbackPanic panicOrigin = iota
	actorPanic
	actorAssertion
	cleanupPanic
)

// panicFailure keeps the panic message separate from the stack so retries can
// compare messages. value holds the panic value if it is an error. misuse
// marks a panic with a misuse value.
type panicFailure struct {
	raw            any // value recovered by Go
	payload        any // value normalized for native projection
	message, stack string
	value          error
	misuse         bool
	exited         bool // a callback ended the goroutine of a worker, so never replay the path
	callback       callbackKind
	origin         panicOrigin
	fairAction     bool // a callback needed to replay this panic
	responseCheck  bool // replay checked earlier progress obligations first
}

// Error includes the stack captured in the panicking goroutine.
func (p *panicFailure) Error() string { return p.message + "\n" + p.stack }

// Unwrap exposes the panic value, such as the Violation of Actor.Fatal.
func (p *panicFailure) Unwrap() error { return p.value }

// valueText formats v like %v. fmt reports a panic in v's methods as text,
// but panics itself if the panic value cannot be formatted either.
func valueText(v any) string { return formatValue("%v", v) }

func formatValue(format string, v any) (text string) {
	defer func() {
		if recover() != nil {
			text = fmt.Sprintf("%T that cannot be formatted", v)
		}
	}()
	walk := formatWalk{active: make(map[panicRef]bool), left: 1 << 16}
	if walk.unsafe(reflect.Indirect(reflect.ValueOf(v))) {
		if walk.left < 0 {
			return fmt.Sprintf("%T too large to format", v)
		}
		return fmt.Sprintf("%T containing a cycle", v)
	}
	return fmt.Sprintf(format, v)
}

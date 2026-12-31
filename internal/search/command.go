package search

import (
	"flag"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/loov/schedtest/internal/command"
)

// startDir is the directory the test binary started in, before a test
// could change it. With -trimpath, source paths resolve from here.
var StartDir = func() string {
	dir, err := os.Getwd()
	if err != nil {
		return "."
	}
	return dir
}()

func (m *Machine[S]) scheduling() command.Scheduling {
	if m.bind.Managed == nil {
		return m.bind.Execution.scheduling()
	}
	if m.bind.Managed.SharedMemory() {
		return command.SharedMemory
	}
	return command.Model
}

// reportRun writes a separate failure file for each failing test so packages
// can run concurrently under the CLI.
func ReportRun(t testing.TB, scheduling command.Scheduling, o Options, st Stats, err error) {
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
	f, ok := SearchFailure(err)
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
	if f.Script != nil {
		prefix = f.Script.context + ": "
	}
	r := command.Record{Scheduling: scheduling, Package: StartDir, Test: t.Name(), Schedule: Schedule(f.Reproducer()), Cause: prefix + FailureSignature(f.Cause)}
	if p, ok := Find[*PanicFailure](f.Cause); ok {
		key, complete := p.key()
		if !complete {
			t.Log("schedtest: no schedule saved because the panic text is incomplete")
			return
		}
		typ, err := recordedType(key.typ)
		if err != nil {
			t.Errorf("schedtest: cannot identify the panic type for replay: %v", err)
			return
		}
		r.PanicType = typ
		r.PanicOrigin = [...]string{CallbackPanic: "callback", ActorPanic: "actor", ActorAssertion: "assertion", CleanupPanic: "cleanup"}[key.origin]
	} else if p, ok := Find[ModelPanic](f.Cause); ok {
		r.PanicType = p.Type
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
	NoCallback callbackKind = iota
	TraceCallback
	reductionCallback
)

// panicOrigin distinguishes ordinary callbacks, actor execution and the
// defers run by cancelling an unfinished native path.
type PanicOrigin uint8

const (
	CallbackPanic PanicOrigin = iota
	ActorPanic
	ActorAssertion
	CleanupPanic
)

// panicFailure keeps the panic message separate from the stack so retries can
// compare messages. value holds the panic value if it is an error. misuse
// marks a panic with a misuse value.
type PanicFailure struct {
	Raw            any // value recovered by Go
	Payload        any // value normalized for native projection
	Message, stack string
	incomplete     bool // the message includes a placeholder for the panic value
	Value          error
	misuse         bool
	exited         bool // a callback ended the goroutine of a worker, so never replay the path
	callback       callbackKind
	Origin         PanicOrigin
	fairAction     bool // a callback needed to replay this panic
	responseCheck  bool // replay checked earlier progress obligations first
}

// Error includes the stack captured in the panicking goroutine.
func (p *PanicFailure) Error() string { return p.Message + "\n" + p.stack }

// Unwrap exposes the panic value, such as the Violation of Actor.Fatal.
func (p *PanicFailure) Unwrap() error { return p.Value }

// valueText formats v like %v. fmt reports a panic in v's methods as text,
// but panics itself if the panic value cannot be formatted either.
func valueText(v any) string { return FormatValue("%v", v) }

func FormatValue(format string, v any) string {
	text, _ := formatText(format, v)
	return text
}

// formatText reports whether the result can identify a panic on replay.
func formatText(format string, v any) (text string, complete bool) {
	defer func() {
		if recover() != nil {
			text = fmt.Sprintf("%T that cannot be formatted", v)
			// A zero-sized value carries no data beyond its type.
			// The separate panic type key identifies it even when
			// its Error method panics with the same value.
			complete = v != nil && reflect.TypeOf(v).Size() == 0
		}
	}()
	walk := formatWalk{active: make(map[panicRef]bool), left: 1 << 16}
	if walk.unsafe(reflect.Indirect(reflect.ValueOf(v))) {
		if walk.left < 0 {
			return fmt.Sprintf("%T too large to format", v), false
		}
		return fmt.Sprintf("%T containing a cycle", v), false
	}
	return fmt.Sprintf(format, v), true
}

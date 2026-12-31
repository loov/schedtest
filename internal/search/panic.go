package search

import (
	"errors"
	"io"
	"io/fs"
	"reflect"
	"runtime"
	"runtime/debug"

	"github.com/loov/schedtest/internal/modelruntime"
)

func nativePayload(value any, text string) any {
	if p, ok := value.(*runtime.TypeAssertionError); ok {
		if p == nil {
			return p
		}
		if *p == (runtime.TypeAssertionError{}) {
			return *p
		}
	}
	// panic(nil) produces a non-nil *runtime.PanicNilError. Preserve
	// an explicit nil pointer even though its Error method says the same.
	if p, ok := value.(*runtime.PanicNilError); ok && p == nil {
		return p
	}
	// Code under test can implement runtime.Error too.
	if _, ok := value.(runtime.Error); ok {
		t := reflect.TypeOf(value)
		if t.Kind() == reflect.Pointer {
			t = t.Elem()
		}
		if t.PkgPath() == "runtime" || t.PkgPath() == "internal/runtime/maps" {
			return RuntimeError(text)
		}
	}
	return value
}

// modelPanic keeps the type separate from the text of the fault.
// Existing failures and saved schedules still match through Fault.
type ModelPanic struct {
	Fault
	Type string
}

func (p ModelPanic) Unwrap() error { return p.Fault }

// runtimeError is a panic that Go raises as a runtime error, which a
// deferred function can recover. Its text is the one Go prints.
type RuntimeError string

func (e RuntimeError) Error() string { return string(e) }

// contractViolation stops the actor with a failed contract, see
// executor.recoverFailure.
type ContractViolation string

// hostSentinels keeps the identity and text of errors from packages
// whose initializers the model does not load.
var HostSentinels = map[string]error{
	"io.EOF":                io.EOF,
	"io.ErrUnexpectedEOF":   io.ErrUnexpectedEOF,
	"io.ErrShortWrite":      io.ErrShortWrite,
	"io.ErrShortBuffer":     io.ErrShortBuffer,
	"io.ErrClosedPipe":      io.ErrClosedPipe,
	"io.ErrNoProgress":      io.ErrNoProgress,
	"errors.ErrUnsupported": errors.ErrUnsupported,
	"os.ErrInvalid":         fs.ErrInvalid,
	"os.ErrClosed":          fs.ErrClosed,
	"io/fs.SkipDir":         fs.SkipDir,
	"io/fs.SkipAll":         fs.SkipAll,
	"io/fs.ErrInvalid":      fs.ErrInvalid,
	"io/fs.ErrClosed":       fs.ErrClosed,
	"os.ErrPermission":      fs.ErrPermission,
	"os.ErrExist":           fs.ErrExist,
	"os.ErrNotExist":        fs.ErrNotExist,
	"io/fs.ErrPermission":   fs.ErrPermission,
	"io/fs.ErrExist":        fs.ErrExist,
	"io/fs.ErrNotExist":     fs.ErrNotExist,
}

// CatchPanic captures the stack in the panicking goroutine before synctest
// tears down the run.
func CatchPanic(err *error) {
	if v := recover(); v != nil {
		*err = PanicError(v)
	}
}

func PanicError(v any) error {
	fair, fromAction := v.(fairPanic)
	if fromAction {
		v = fair.value
	}
	if p, ok := v.(ModelPanic); ok {
		return p
	}
	if msg, ok := v.(ContractViolation); ok {
		return Violation(msg)
	}
	if msg, ok := v.(modelruntime.Limitation); ok {
		return Limitation("model: " + string(msg))
	}
	_, misused := v.(Misuse)
	value, _ := v.(error)
	text, complete := formatText("%v", v)
	return &PanicFailure{
		Raw:        v,
		incomplete: !complete,
		Payload:    nativePayload(v, text),
		Message:    "panic: " + text,
		stack:      string(debug.Stack()),
		Value:      Sound(value),
		misuse:     misused,
		fairAction: fromAction,
	}
}

// Misuse is the panic value for a call that breaks a schedtest API
// contract, such as Go after setup. The failure it causes is reported
// but never matched or minimized, because it says nothing about the code
// under test.
type Misuse string

package modeltest

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"syscall"
	"testing"

	"github.com/loov/schedtest"
	"github.com/loov/schedtest/native"
)

// TestErrorChain checks error identity and matching through wrapping and
// joining.
func TestErrorChain(t *testing.T) {
	schedtest.Check(t, func(s *schedtest.Scenario) {
		ch := make(chan error, 1)
		s.Go("", func(*schedtest.Actor) {
			cause := errors.New("oops")
			wrapped := fmt.Errorf("read: %w", cause)
			if errors.Unwrap(wrapped) != cause || errors.Is(cause, errors.New("oops")) {
				panic("identity")
			}
			ch <- errors.Join(nil, wrapped, context.Canceled)
		})
		s.Go("", func(*schedtest.Actor) {
			err := <-ch
			if !errors.Is(err, context.Canceled) || errors.Unwrap(err) != nil || err.Error() != "read: oops\ncontext canceled" {
				panic("join")
			}
		})
	}, schedtest.Options{})
}

// reason gives a package-level value a pointer method for replacement testing.
type reason string

var shutdown = reason("shutdown")

// err panics if execution reaches the original method.
func (r *reason) err() error { panic("not modeled") }

// reasonError converts the replacement's receiver into an error with the same
// text.
func reasonError(r *reason) error { return errors.New(string(*r)) }

// TestReplacementReceiver checks that the replacement can read a global
// through its pointer receiver.
func TestReplacementReceiver(t *testing.T) {
	cfg := schedtest.ModelConfig{Replace: map[string]string{"modeltest.reason.err": schedtest.Replacement(reasonError)}}
	cfg.Check(t, func(s *schedtest.Scenario) {
		s.Go("", func(*schedtest.Actor) {
			if shutdown.err().Error() != "shutdown" {
				panic("wrong reason")
			}
		})
	}, schedtest.Options{})
}

// plainError has neither Is nor Unwrap, so matching uses equality only.
type plainError struct{ code int }

func (e *plainError) Error() string { return "plain" }

// TestErrorMatching checks errors.Is and errors.As against custom and
// wrapped errors.
func TestErrorMatching(t *testing.T) {
	schedtest.ModelConfig{}.Check(t, func(s *schedtest.Scenario) {
		s.Go("", func(*schedtest.Actor) {
			var none error
			if e := fmt.Errorf("x: %w", none); e.Error() != "x: %!w(<nil>)" || errors.Unwrap(e) != nil {
				panic("nil %w")
			}
			plain := &plainError{1}
			if errors.Is(plain, io.EOF) || !errors.Is(plain, plain) {
				panic("plain Is")
			}
			var u interface{ Unwrap() error }
			if !errors.As(fmt.Errorf("a: %w", errors.New("b")), &u) || u.Unwrap().Error() != "b" {
				panic("As wrap node")
			}
			var p *plainError
			if !errors.As(errors.Join(io.EOF, &plainError{2}), &p) || p.code != 2 {
				panic("As plain")
			}
		})
	}, schedtest.Options{})
}

// TestErrnoMatching checks errno text, errors.Is and errors.As through a
// wrapper.
func TestErrnoMatching(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		s.Go("", func(a *schedtest.Actor) {
			wrapped := fmt.Errorf("read: %w", syscall.ECONNRESET)
			var errno syscall.Errno
			if !errors.As(wrapped, &errno) || errno != syscall.ECONNRESET || !errors.Is(wrapped, syscall.ECONNRESET) || errors.Is(wrapped, syscall.EPIPE) {
				panic("errno match")
			}
			a.Fatalf("%s", wrapped.Error())
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.Explore(schedtest.Options{})
	if want := "read: " + syscall.ECONNRESET.Error(); err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("want %q, got %v", want, err)
	}
}

// TestNilValueMethod checks that calling a value method through a nil
// pointer panics like Go does.
func TestNilValueMethod(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		s.Go("", func(a *schedtest.Actor) {
			var p *syscall.Errno
			var e error = p
			a.Fatalf("%s", e.Error())
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.Explore(schedtest.Options{})
	if want := "value method syscall.Errno.Error called using nil *Errno pointer"; err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("want %q, got %v", want, err)
	}
}

// TestDeadlineTimeout checks that both deadline sentinels report a timeout
// through type assertions, errors.As and the Timeout method.
func TestDeadlineTimeout(t *testing.T) {
	schedtest.ModelConfig{}.Check(t, func(s *schedtest.Scenario) {
		s.Go("", func(*schedtest.Actor) {
			for _, err := range []error{os.ErrDeadlineExceeded, context.DeadlineExceeded} {
				var x any = err
				if to, ok := x.(interface{ Timeout() bool }); !ok || !to.Timeout() {
					panic("not a timeout")
				}
				if tmp, ok := x.(interface{ Temporary() bool }); !ok || !tmp.Temporary() {
					panic("not temporary")
				}
				var ne net.Error
				if !errors.As(fmt.Errorf("read: %w", err), &ne) || !ne.Timeout() {
					panic("not a net.Error")
				}
			}
			var x any = io.EOF
			if _, ok := x.(net.Error); ok {
				panic("EOF is a net.Error")
			}
		})
	}, schedtest.Options{})
}

// wrappedError unwraps to its cause.
type wrappedError struct{ cause error }

func (e *wrappedError) Error() string { return "wrapped" }
func (e *wrappedError) Unwrap() error { return e.cause }

// codeError matches any codeError with the same code.
type codeError struct{ code int }

func (e codeError) Error() string        { return "code" }
func (e codeError) Is(target error) bool { t, ok := target.(codeError); return ok && t.code == e.code }
func (e codeError) As(target any) bool {
	p, ok := target.(*coder)
	if ok {
		*p = codeView{e.code}
	}
	return ok
}

// coder is an errors.As target that only codeError.As fills.
type coder interface {
	error
	Code() int
}

type codeView struct{ code int }

func (v codeView) Error() string { return "view" }
func (v codeView) Code() int     { return v.code }

func (e codeError) Unwrap() []error { return []error{io.EOF} }

// TestCustomErrorMethods checks that errors.Is, As and Unwrap call the
// Is, As and Unwrap methods of errors in the tree, also below built-in
// errors.
func TestCustomErrorMethods(t *testing.T) {
	schedtest.Check(t, func(s *schedtest.Scenario) {
		s.Go("", func(*schedtest.Actor) {
			wrapped := &wrappedError{io.EOF}
			if errors.Unwrap(wrapped) != io.EOF || !errors.Is(wrapped, io.EOF) {
				panic("lost cause")
			}
			err := &wrappedError{errors.Join(errors.New("short"), codeError{7})}
			if !errors.Is(err, codeError{7}) || errors.Is(err, codeError{8}) || !errors.Is(err, io.EOF) {
				panic("Is")
			}
			var c coder
			if !errors.As(err, &c) || c.Code() != 7 {
				panic("As method")
			}
			var w *wrappedError
			if !errors.As(errors.Join(io.EOF, wrapped), &w) || w != wrapped {
				panic("As type")
			}
		})
	}, schedtest.Options{})
}

// TestErrorsAsType checks errors.AsType with a concrete type, an
// interface filled by an As method and a type that is not in the tree.
func TestErrorsAsType(t *testing.T) {
	schedtest.Check(t, func(s *schedtest.Scenario) {
		s.Go("", func(*schedtest.Actor) {
			wrapped := &wrappedError{io.EOF}
			err := errors.Join(io.EOF, wrapped, codeError{7})
			if w, ok := errors.AsType[*wrappedError](err); !ok || w != wrapped {
				panic("concrete")
			}
			if c, ok := errors.AsType[coder](err); !ok || c.Code() != 7 {
				panic("As method")
			}
			if v, ok := errors.AsType[codeView](io.EOF); ok || v.code != 0 {
				panic("missing type")
			}
		})
	}, schedtest.Options{})
}

// TestIOSentinels checks the identity and text of the io errors.
func TestIOSentinels(t *testing.T) {
	schedtest.Check(t, func(s *schedtest.Scenario) {
		s.Go("", func(*schedtest.Actor) {
			for _, c := range []struct {
				err  error
				text string
			}{
				{io.EOF, "EOF"},
				{io.ErrUnexpectedEOF, "unexpected EOF"},
				{io.ErrShortWrite, "short write"},
				{io.ErrShortBuffer, "short buffer"},
				{io.ErrClosedPipe, "io: read/write on closed pipe"},
				{io.ErrNoProgress, "multiple Read calls return no data or error"},
			} {
				wrapped := fmt.Errorf("read: %w", c.err)
				if c.err.Error() != c.text || !errors.Is(wrapped, c.err) || wrapped.Error() != "read: "+c.text {
					panic(c.text)
				}
			}
			if errors.Is(io.ErrUnexpectedEOF, io.EOF) {
				panic("distinct")
			}
		})
	}, schedtest.Options{})
}

// errOpaque is a configured sentinel whose text the model cannot compute.
var errOpaque = fmt.Errorf("opaque %d", 1)

// TestSentinelFailureText checks that Fatalf prints a configured sentinel
// without errors.New text by its configured name instead of failing.
func TestSentinelFailureText(t *testing.T) {
	m, err := schedtest.ModelConfig{Sentinels: []string{"modeltest.errOpaque"}}.Compile(func(s *schedtest.Scenario) {
		s.Go("", func(a *schedtest.Actor) {
			a.Fatalf("got %v", errOpaque)
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.Explore(schedtest.Options{})
	if _, ok := errors.AsType[schedtest.Violation](err); !ok || !strings.Contains(err.Error(), "got modeltest.errOpaque") {
		t.Fatalf("expected violation naming modeltest.errOpaque, got %v", err)
	}
}

// TestCustomErrorFailureText checks that Fatal accepts a custom error
// passed directly, as it does one held in an error variable, and prints
// its type name since the model does not call Error methods.
func TestCustomErrorFailureText(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		s.Go("", func(a *schedtest.Actor) {
			a.Fatal(&plainError{1})
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.Explore(schedtest.Options{})
	if err == nil || !strings.Contains(err.Error(), "internal/modeltest.plainError)") {
		t.Fatalf("expected the type name in the failure, got %v", err)
	}
}

// box has a value method, so a nil *box calls it through a nil check.
type box[T any] struct{ _ T }

func (b box[T]) Error() string { return "box" }

// TestErrnoIs checks errors.Is of an errno and the sentinels its Is method
// knows, directly and under a custom wrapper, on both runners.
func TestErrnoIs(t *testing.T) {
	setup := func(s *schedtest.Scenario) {
		s.Go("", func(a *schedtest.Actor) {
			code := syscall.EACCES
			for _, err := range []error{code, &code, &wrapError{code}, &wrapError{&code}} {
				if !errors.Is(err, os.ErrPermission) || errors.Is(err, os.ErrNotExist) {
					a.Fatal("wrong match")
				}
			}
			if !code.Is(os.ErrPermission) || errors.Is(&code, code) || !errors.Is(&code, &code) {
				a.Fatal("wrong pointer match")
			}
			if !errors.Is(&wrapError{syscall.ENOSYS}, errors.ErrUnsupported) || errors.Is(&wrapError{syscall.EINVAL}, errors.ErrUnsupported) {
				a.Fatal("wrong support match")
			}
		})
	}
	if _, err := native.Explore(t, setup, schedtest.Options{}); err != nil {
		t.Fatal(err)
	}
	schedtest.ModelConfig{Sentinels: []string{"os.ErrPermission", "os.ErrNotExist", "errors.ErrUnsupported"}}.Check(t, setup, schedtest.Options{})
}

func TestErrnoTimeout(t *testing.T) {
	setup := func(s *schedtest.Scenario) {
		s.Go("", func(*schedtest.Actor) {
			for _, code := range []syscall.Errno{syscall.ETIMEDOUT, syscall.EINTR, syscall.EINVAL} {
				if code.Timeout() != (code == syscall.ETIMEDOUT) || code.Temporary() != (code != syscall.EINVAL) {
					panic("wrong errno status")
				}
				for _, e := range []net.Error{code, &code} {
					if e.Timeout() != code.Timeout() || e.Temporary() != code.Temporary() {
						panic("wrong timeout or temporary status")
					}
				}
			}
		})
	}
	if _, err := native.Explore(t, setup, schedtest.Options{}); err != nil {
		t.Fatal(err)
	}
	schedtest.Check(t, setup, schedtest.Options{})
}

type privateMessage string

func (privateMessage) Error() string { return "redacted" }

func TestScalarErrorFailureText(t *testing.T) {
	type count int
	for i := range 3 {
		m, err := schedtest.CompileCase(i, func(s *schedtest.Scenario, i int) {
			s.Go("report", func(a *schedtest.Actor) {
				var e error = privateMessage("payload")
				switch i {
				case 0:
					a.Fatal(e, count(3))
				case 1:
					a.Fatalf("%v %d", privateMessage("payload"), count(3))
				case 2:
					t.Errorf("%v %d", e, count(3))
				}
			})
		})
		if err != nil {
			t.Fatal(err)
		}
		_, err = m.Explore(schedtest.Options{})
		if v, ok := errors.AsType[schedtest.Violation](err); !ok || !strings.HasSuffix(v.Error(), "modeltest.privateMessage) 3") {
			t.Errorf("case %d: want error type and count, got %v", i, err)
		}
	}
}

func TestSentinelPanicText(t *testing.T) {
	cfg := schedtest.ModelConfig{Sentinels: []string{"modeltest.errOpaque"}}
	for _, setup := range []func(*schedtest.Scenario){
		func(s *schedtest.Scenario) {
			s.Go("panic", func(*schedtest.Actor) { panic(errOpaque) })
		},
		func(s *schedtest.Scenario) {
			s.Go("joined", func(*schedtest.Actor) { panic(errors.Join(errOpaque)) })
		},
		func(s *schedtest.Scenario) {
			s.Go("rethrow", func(*schedtest.Actor) {
				defer func() { panic(recover()) }()
				panic(errOpaque)
			})
		},
	} {
		m, err := cfg.Compile(setup)
		if err != nil {
			t.Fatal(err)
		}
		_, err = m.Explore(schedtest.Options{})
		if v, ok := errors.AsType[schedtest.Fault](err); !ok || !strings.HasSuffix(v.Error(), "panic: modeltest.errOpaque") {
			t.Errorf("want panic naming opaque sentinel, got %v", err)
		}
	}
}

func TestScalarErrorPanicText(t *testing.T) {
	type count int
	for i, want := range []string{"modeltest.privateMessage)", "modeltest.privateMessage)", "modeltest.numericError)", "panic: 3"} {
		m, err := schedtest.CompileCase(i, func(s *schedtest.Scenario, i int) {
			s.Go("panic", func(*schedtest.Actor) {
				switch i {
				case 0:
					panic(privateMessage("payload"))
				case 1:
					var e error = privateMessage("payload")
					panic(e)
				case 2:
					defer func() { panic(recover()) }()
					panic(numericError(42))
				default:
					panic(count(3))
				}
			})
		})
		if err != nil {
			t.Fatal(err)
		}
		_, err = m.Explore(schedtest.Options{})
		if v, ok := errors.AsType[schedtest.Fault](err); !ok || !strings.HasSuffix(v.Error(), want) {
			t.Errorf("case %d: want %q, got %v", i, want, err)
		}
	}
}

// A join may contain errors that the model can label but cannot
// print without running their Error methods.
func TestJoinedCustomFailureText(t *testing.T) {
	for i, want := range []string{"plainError)", "privateMessage)", "plainError)", "plainError)"} {
		m, err := schedtest.CompileCase(i, func(s *schedtest.Scenario, i int) {
			s.Go("join", func(a *schedtest.Actor) {
				switch i {
				case 0:
					a.Fatal(errors.Join(&plainError{1}))
				case 1:
					a.Fatalf("%v", errors.Join(io.EOF, errors.Join(privateMessage("secret"))))
				case 2:
					panic(errors.Join((*plainError)(nil)))
				case 3:
					defer func() { panic(recover()) }()
					panic(errors.Join(io.EOF, errors.Join(&plainError{1})))
				}
			})
		})
		if err != nil {
			t.Fatal(err)
		}
		_, err = m.Explore(schedtest.Options{})
		if i < 2 {
			if v, ok := errors.AsType[schedtest.Violation](err); !ok || !strings.HasSuffix(v.Error(), want) {
				t.Errorf("case %d: want violation ending in %q, got %v", i, want, err)
			}
		} else if f, ok := errors.AsType[schedtest.Fault](err); !ok || !strings.HasSuffix(f.Error(), want) {
			t.Errorf("case %d: want panic ending in %q, got %v", i, want, err)
		}
	}
}

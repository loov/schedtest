package modeltest

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"

	"github.com/loov/schedtest"
)

type sentinelBusy struct{ n int }

func (*sentinelBusy) Error() string { return "busy" }
func (*sentinelBusy) Timeout() bool { return true }

type sentinelLike struct{ n int }

func (*sentinelLike) Error() string        { return "like" }
func (*sentinelLike) Is(target error) bool { return target == io.EOF }

type sentinelWrap struct{ err error }

func (w *sentinelWrap) Error() string { return "wrap" }
func (w *sentinelWrap) Unwrap() error { return w.err }

type sentinelTimeout interface{ Timeout() bool }

func newSentinel(n int) error { return &sentinelBusy{n} }

// The model knows only the identity of these variables.
var (
	errSentinelBusy  error = &sentinelBusy{1}
	errSentinelLike  error = &sentinelLike{1}
	errSentinelWrap  error = &sentinelWrap{io.EOF}
	errSentinelCall        = newSentinel(1)
	errSentinelText        = fmt.Errorf("text %d", 1)
	errSentinelErrno error = syscall.EACCES
	errSentinelPlain       = errors.New("plain")
	errSentinelMoved       = errors.New("moved")
)

func init() { errSentinelMoved = &sentinelBusy{2} }

var sentinelConfig = schedtest.ModelConfig{Sentinels: []string{
	"modeltest.errSentinelBusy", "modeltest.errSentinelLike", "modeltest.errSentinelWrap", "modeltest.errSentinelCall",
	"modeltest.errSentinelText", "modeltest.errSentinelErrno", "modeltest.errSentinelMoved",
}}

type sentinelCase struct {
	name string
	// refused marks a question about a value that the model does not have.
	// The others give true.
	refused bool
	run     func() bool
}

func sentinelTypes() []sentinelCase {
	return []sentinelCase{
		{"as", true, func() bool { var b *sentinelBusy; return errors.As(errSentinelBusy, &b) }},
		{"as type", true, func() bool { _, ok := errors.AsType[*sentinelBusy](errSentinelBusy); return ok }},
		{"as interface", true, func() bool { var b sentinelTimeout; return errors.As(errSentinelBusy, &b) }},
		{"as in join", true, func() bool { var b *sentinelBusy; return errors.As(errors.Join(io.EOF, errSentinelBusy), &b) }},
		{"as in wrapper", true, func() bool { var b *sentinelBusy; return errors.As(&sentinelWrap{errSentinelBusy}, &b) }},
		{"as of call", true, func() bool { var b *sentinelBusy; return errors.As(errSentinelCall, &b) }},
		{"as of reassigned", true, func() bool { var b *sentinelBusy; return errors.As(errSentinelMoved, &b) }},
		{"as of errno", true, func() bool { var b syscall.Errno; return errors.As(errSentinelErrno, &b) }},
		{"assert", true, func() bool { return errSentinelBusy.(*sentinelBusy).n == 1 }},
		{"assert ok", true, func() bool { _, ok := errSentinelBusy.(*sentinelBusy); return ok }},
		{"assert interface", true, func() bool { _, ok := errSentinelBusy.(sentinelTimeout); return ok }},
		{"assert any", true, func() bool { _, ok := any(errSentinelBusy).(sentinelTimeout); return ok }},
		{"switch", true, func() bool {
			switch errSentinelBusy.(type) {
			case sentinelTimeout:
				return true
			}
			return false
		}},
		{"is method", true, func() bool { return errors.Is(errSentinelLike, io.EOF) }},
		{"is method in join", true, func() bool { return errors.Is(errors.Join(errSentinelLike), io.EOF) }},
		{"is method in wrapper", true, func() bool { return errors.Is(&sentinelWrap{errSentinelLike}, io.EOF) }},
		{"is wrapped", true, func() bool { return errors.Is(errSentinelWrap, io.EOF) }},
		{"is of errno and call", true, func() bool { return !errors.Is(syscall.EACCES, errSentinelCall) }},
		{"unwrap", true, func() bool { return errors.Unwrap(errSentinelWrap) == io.EOF }},
		{"text", true, func() bool { return errSentinelMoved.Error() == "busy" }},
		{"atomic value", true, func() bool {
			var v atomic.Value
			v.Store(errSentinelCall)
			v.Store(io.EOF)
			return false
		}},
		{"context key", true, func() bool {
			return context.WithValue(context.Background(), errSentinelCall, 1).Value(errSentinelCall) == 1
		}},

		{"equal", false, func() bool { err := errSentinelBusy; return err == errSentinelBusy && err != nil && err != io.EOF }},
		{"is", false, func() bool {
			err := errSentinelBusy
			return errors.Is(err, errSentinelBusy) && errors.Is(errors.Join(io.EOF, err), errSentinelBusy) && errors.Is(&sentinelWrap{err}, errSentinelBusy)
		}},
		{"is not", false, func() bool {
			return !errors.Is(io.EOF, errSentinelBusy) && !errors.Is(errors.New("busy"), errSentinelBusy) && !errors.Is(&sentinelWrap{io.EOF}, errSentinelBusy)
		}},
		{"is without hooks", false, func() bool {
			return !errors.Is(errSentinelBusy, io.EOF) && !errors.Is(errSentinelText, io.EOF) && !errors.Is(errSentinelBusy, errSentinelText) && errors.Unwrap(errSentinelBusy) == nil
		}},
		{"is of errno", false, func() bool { return !errors.Is(syscall.EACCES, errSentinelBusy) }},
		{"switch value", false, func() bool {
			switch err := errSentinelBusy; err {
			case io.EOF:
				return false
			case errSentinelBusy:
				return true
			}
			return false
		}},
		{"map key", false, func() bool {
			m := map[error]int{io.EOF: 1, errSentinelBusy: 2}
			return m[errSentinelBusy] == 2 && m[io.EOF] == 1
		}},
		{"any", false, func() bool {
			x := any(errSentinelBusy)
			_, number := x.(int)
			err, ok := x.(error)
			return !number && ok && err == errSentinelBusy
		}},
		{"recover", false, func() (ok bool) {
			defer func() {
				switch x := recover().(type) {
				case string:
				case error:
					ok = x == errSentinelBusy
				}
			}()
			panic(errSentinelBusy)
		}},
		{"other type", false, func() bool {
			var w *sentinelWrap
			_, ok := errSentinelBusy.(*sentinelWrap)
			return !ok && !errors.As(errSentinelBusy, &w)
		}},
		{"other atomic value", false, func() (failed bool) {
			var v atomic.Value
			v.Store(errSentinelBusy)
			defer func() { failed = recover() != nil }()
			v.Store(io.EOF)
			return false
		}},
		{"same atomic value", false, func() bool {
			var v atomic.Value
			v.Store(errSentinelBusy)
			v.Store(errSentinelBusy)
			return v.CompareAndSwap(errSentinelBusy, errSentinelBusy) && v.Load() == errSentinelBusy
		}},
		{"known", false, func() bool {
			var b *sentinelBusy
			var timeout sentinelTimeout
			return !errors.As(io.EOF, &b) && !errors.As(errSentinelPlain, &b) && !errors.As(errSentinelText, &b) && !errors.Is(errSentinelPlain, io.EOF) &&
				errors.As(context.DeadlineExceeded, &timeout) && !errors.As(context.Canceled, &timeout) &&
				errSentinelPlain.Error() == "plain" && errors.Unwrap(io.EOF) == nil
		}},
	}
}

// TestSentinelTypes refuses what depends on the type or methods of a
// sentinel with an unknown value, and answers what its identity decides.
func TestSentinelTypes(t *testing.T) {
	testSentinels(t, sentinelTypes(), func(s *schedtest.Scenario, i int) {
		s.Go("", func(a *schedtest.Actor) {
			if !sentinelTypes()[i].run() {
				a.Fatal("want true")
			}
		})
	})
}

func testSentinels(t *testing.T, cases []sentinelCase, setup func(*schedtest.Scenario, int)) {
	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if !tc.refused && !tc.run() {
				t.Fatal("want true in Go")
			}
			m, err := schedtest.CompileCaseWithConfig(sentinelConfig, i, setup)
			if err != nil {
				t.Fatal(err)
			}
			_, err = m.Explore(schedtest.Options{})
			if !tc.refused {
				if err != nil {
					t.Fatal(err)
				}
			} else if _, ok := errors.AsType[schedtest.Limitation](err); !ok || !strings.Contains(err.Error(), "modeltest.errSentinel") || !strings.Contains(err.Error(), "sentinel_value_test.go:") {
				t.Fatalf("want a limitation that names the sentinel, got %v", err)
			}
		})
	}
}

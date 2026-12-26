package modeltest

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"

	"github.com/loov/schedtest"
	"github.com/loov/schedtest/internal/modeltest/testdata/relay"
	relayinner "github.com/loov/schedtest/internal/modeltest/testdata/relay/inner"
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

func nilSentinel[T any]() error { return nil }

func maybeSentinel(yes bool) error {
	if yes {
		return &sentinelBusy{}
	}
	return nil
}

var (
	errSentinelZero     error
	errSentinelNil      error = nil
	errSentinelAlias          = errSentinelZero
	errSentinelNilCall        = nilSentinel[int]()
	errSentinelMaybe          = maybeSentinel(false)
	errSentinelTypedNil error = (*sentinelBusy)(nil)
)

// The model knows only the identity of these variables.
var (
	errSentinelBusy error = &sentinelBusy{1}
	errSentinelLike error = &sentinelLike{1}
	errSentinelWrap error = &sentinelWrap{io.EOF}
	errSentinelCall       = newSentinel(1)
	errSentinelText       = fmt.Errorf("text %d", 1)

	errSentinelExtra   = relay.ErrExtra
	errSentinelLiteral = fmt.Errorf("text")
	errSentinelNilArgs = relay.ErrNilArgs

	errSentinelErrno error = syscall.EACCES
	errSentinelPlain       = errors.New("plain")
	errSentinelMoved       = errors.New("moved")
)

type (
	sentinelVoid struct{}
	sentinelCode int
	sentinelList []int
)

func (*sentinelVoid) Error() string { return "void" }
func (sentinelCode) Error() string  { return "code" }
func (sentinelList) Error() string  { return "list" }

func listSentinel() error { return sentinelList{1} }

type sentinelBox[T any] struct{ value T }
type sentinelReal float64

func (sentinelBox[T]) Error() string { return "box" }
func (sentinelReal) Error() string   { return "real" }

var (
	errSentinelUnknownList       = listSentinel()
	errSentinelBox         error = sentinelBox[any]{sentinelList{1}}
	errSentinelIntBox      error = sentinelBox[int]{1}
	errSentinelNaN         error = sentinelReal(math.NaN())
	errSentinelNaNAlias          = errSentinelNaN
	errSentinelReal        error = sentinelReal(1)
	errSentinelFloats      error = sentinelBox[[1]float64]{[1]float64{math.NaN()}}
)

func pickSentinel() error { return errSentinelBusy }

var sentinelPointer = &sentinelBusy{3}

// Some of these variables hold the same value as another.
var (
	errAliasChain           = errAliasBusy
	errAliasBusy            = errSentinelBusy
	errAliasInner           = relay.ErrInner
	errAliasPlain           = errSentinelPlain
	errAliasEOF             = io.EOF
	errAliasCanceled        = context.Canceled
	errAliasMoved           = errSentinelMoved
	errSentinelOther  error = &sentinelBusy{1}
	errSentinelPicked       = pickSentinel()
	errSentinelShared error = sentinelPointer
	errSentinelAgain  error = sentinelPointer
	errSentinelEmpty  error = &sentinelVoid{}
	errSentinelVoid   error = &sentinelVoid{}
	errSentinelCode   error = sentinelCode(3)
	errSentinelSame   error = sentinelCode(3)
	errSentinelFar    error = sentinelCode(4)
	errSentinelList   error = sentinelList{1}
)

func init() { errSentinelMoved = &sentinelBusy{2} }

var sentinelConfig = schedtest.ModelConfig{Sentinels: []string{
	"modeltest.errSentinelZero", "modeltest.errSentinelNil", "modeltest.errSentinelAlias",
	"modeltest.errSentinelNilCall", "modeltest.errSentinelMaybe", "modeltest.errSentinelTypedNil",
	"modeltest.errSentinelBusy", "modeltest.errSentinelLike", "modeltest.errSentinelWrap", "modeltest.errSentinelCall",
	"modeltest.errSentinelExtra", "modeltest.errSentinelLiteral", "modeltest.errSentinelNilArgs",
	"modeltest.errSentinelText", "modeltest.errSentinelErrno", "modeltest.errSentinelMoved",
	"modeltest.errAliasBusy", "modeltest.errAliasChain", "modeltest.errAliasInner", "modeltest.errAliasPlain",
	"modeltest.errAliasEOF", "modeltest.errAliasCanceled", "modeltest.errAliasMoved", "modeltest.errSentinelOther",
	"modeltest.errSentinelPicked", "modeltest.errSentinelShared", "modeltest.errSentinelAgain", "modeltest.errSentinelEmpty",
	"modeltest.errSentinelVoid", "modeltest.errSentinelCode", "modeltest.errSentinelSame", "modeltest.errSentinelFar",
	"modeltest.errSentinelBox", "modeltest.errSentinelIntBox", "modeltest.errSentinelNaN", "modeltest.errSentinelNaNAlias",
	"modeltest.errSentinelReal", "modeltest.errSentinelFloats", "modeltest.errSentinelUnknownList", "modeltest.errSentinelList",
	"github.com/loov/schedtest/internal/modeltest/testdata/relay.ErrInner",
	"github.com/loov/schedtest/internal/modeltest/testdata/relay/inner.Err",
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
		{"extra argument", true, func() bool { return errSentinelExtra.Error() == "text%!(EXTRA int=1)" }},
		{"literal", false, func() bool { return errSentinelLiteral.Error() == "text" && errSentinelNilArgs.Error() == "text" }},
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

func sentinelNames() []sentinelCase {
	return []sentinelCase{
		{"zero", false, func() bool { return errSentinelZero == nil && nil == errSentinelNil }},
		{"nil call", false, func() bool { return errSentinelNilCall == nil }},
		{"nil alias", false, func() bool { return errors.Is(errSentinelAlias, nil) && errors.Is(nil, errSentinelAlias) }},
		{"nil join", false, func() bool { return errors.Join(errSentinelNil, errSentinelZero) == nil }},
		{"typed nil", false, func() bool { return errSentinelTypedNil != nil && !errors.Is(errSentinelTypedNil, nil) }},
		{"maybe nil", true, func() bool { return errSentinelMaybe == nil }},
		{"maybe nil is", true, func() bool { return errors.Is(nil, errSentinelMaybe) }},
		{"alias", false, func() bool { return errAliasBusy == errSentinelBusy && !(errSentinelBusy != errAliasBusy) }},
		{"chain", false, func() bool { return errAliasChain == errSentinelBusy && errAliasChain == errAliasBusy }},
		{"other package", false, func() bool {
			return errAliasInner == relayinner.Err && relay.ErrInner == relayinner.Err && errAliasInner != errSentinelBusy
		}},
		{"plain alias", false, func() bool { return errAliasPlain == errSentinelPlain && errAliasPlain.Error() == "plain" }},
		{"alias of known", false, func() bool {
			return errAliasEOF == io.EOF && errAliasCanceled == context.Canceled && errAliasEOF != errAliasCanceled
		}},
		{"is alias", false, func() bool {
			return errors.Is(errSentinelBusy, errAliasChain) && errors.Is(&sentinelWrap{errAliasBusy}, errSentinelBusy)
		}},
		{"map alias", false, func() bool { return map[error]int{errSentinelBusy: 1}[errAliasBusy] == 1 }},
		{"switch alias", false, func() bool {
			switch errAliasBusy {
			case io.EOF:
			case errSentinelBusy:
				return true
			}
			return false
		}},
		{"in struct", false, func() bool { return sentinelWrap{errAliasBusy} == sentinelWrap{errSentinelBusy} }},
		{"in array", false, func() bool { return [2]error{io.EOF, errAliasBusy} == [2]error{errAliasEOF, errSentinelBusy} }},
		{"context alias", false, func() bool {
			return context.WithValue(context.Background(), errSentinelBusy, 1).Value(errAliasBusy) == 1
		}},
		{"swap alias", false, func() bool {
			var v atomic.Value
			v.Store(errSentinelBusy)
			return v.CompareAndSwap(errAliasBusy, errAliasBusy)
		}},
		{"different types", false, func() bool {
			return errSentinelBusy != errSentinelLike && errSentinelBusy != errSentinelText && errSentinelText != errSentinelPlain
		}},
		{"different variables", false, func() bool { return errSentinelBusy != errSentinelOther && errSentinelOther != nil }},
		{"fresh values", false, func() bool {
			return errSentinelBusy != error(&sentinelBusy{1}) && errSentinelCall != errors.New("") && errSentinelCall != newSentinel(1) && errSentinelBusy != error(sentinelCode(3))
		}},
		{"same constant", false, func() bool { return errSentinelCode == errSentinelSame && errSentinelCode != errSentinelFar }},

		{"picked", true, func() bool { return errSentinelPicked == errSentinelBusy }},
		{"picked and known", true, func() bool { return errSentinelPicked != io.EOF }},
		{"is picked", true, func() bool { return errors.Is(errSentinelPicked, errSentinelBusy) }},
		{"picked in map", true, func() bool { return map[error]int{errSentinelPicked: 1}[errSentinelBusy] == 1 }},
		{"reassigned", true, func() bool { return errSentinelMoved != errAliasMoved }},
		{"shared pointer", true, func() bool { return errSentinelShared == errSentinelAgain }},
		{"zero size", true, func() bool { return errSentinelEmpty == errSentinelVoid }},
		{"zero size and fresh", true, func() bool { return errSentinelEmpty == error(&sentinelVoid{}) }},
		{"constant and value", true, func() bool { return errSentinelCode == error(sentinelCode(3)) }},
		{"call and value", true, func() bool { return errSentinelCall != error(sentinelCode(3)) }},
		{"is unknown list", true, func() bool { return !errors.Is(errSentinelUnknownList, errSentinelUnknownList) }},
		{"is unknown list in join", true, func() bool {
			return !errors.Is(errors.Join(errSentinelUnknownList), errSentinelUnknownList)
		}},
		{"is unknown list in wrapper", true, func() bool {
			return !errors.Is(&sentinelWrap{errSentinelUnknownList}, errSentinelUnknownList)
		}},
		{"is list", false, func() bool {
			return !errors.Is(errSentinelList, errSentinelList) && !errors.Is(&sentinelWrap{errSentinelList}, errSentinelList)
		}},
		{"unknown list", true, func() bool { return errSentinelUnknownList == errSentinelUnknownList }},
		{"unknown list key", true, func() bool { return len(map[error]int{errSentinelUnknownList: 1}) == 1 }},
		{"interface in box", true, func() bool { return errSentinelBox == errSentinelBox }},
		{"interface in box key", true, func() bool { return len(map[error]int{errSentinelBox: 1}) == 1 }},
		{"interface in box is", true, func() bool { return errors.Is(errSentinelBox, errSentinelBox) }},
		{"NaN alias", true, func() bool { return errSentinelNaN == errSentinelNaNAlias }},
		{"NaN is", true, func() bool { return errors.Is(errSentinelNaN, errSentinelNaN) }},
		{"NaN in array in box", true, func() bool { return errSentinelFloats == errSentinelFloats }},
		{"NaN compare and swap", true, func() bool {
			var v atomic.Value
			v.Store(errSentinelNaN)
			return v.CompareAndSwap(errSentinelNaN, errSentinelNaN)
		}},
		{"reflexive", false, func() bool {
			return errSentinelReal == errSentinelReal && errors.Is(errSentinelIntBox, errSentinelIntBox)
		}},
		{"uncomparable", true, func() bool { return errSentinelList == errSentinelList }},
	}
}

// TestSentinelNames compares sentinels that can hold the same value.
func TestSentinelNames(t *testing.T) {
	testSentinels(t, sentinelNames(), func(s *schedtest.Scenario, i int) {
		s.Go("", func(a *schedtest.Actor) {
			if !sentinelNames()[i].run() {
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
			} else if _, ok := errors.AsType[schedtest.Limitation](err); !ok ||
				!strings.Contains(err.Error(), "modeltest.errSentinel") && !strings.Contains(err.Error(), "relay.ErrExtra") ||
				!strings.Contains(err.Error(), "sentinel_value_test.go:") {
				t.Fatalf("want a limitation that names the sentinel, got %v", err)
			}
		})
	}
}

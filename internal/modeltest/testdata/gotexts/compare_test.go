// Package gotexts runs the programs that TestGoTexts generates.
package gotexts

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/loov/schedtest"
)

// program is one generated snippet. run executes it in Go, and setup
// compares its result with want in the model.
type program struct {
	pattern int
	text    string
	run     func() string
	setup   func(s *schedtest.Scenario, want string)
}

type grade int

type levelName string

type myInt int

func (i myInt) V() int  { return int(i) }
func (i *myInt) P() int { return int(*i) }

type myErr struct{}

func (myErr) Error() string { return "my" }

type ptrErr struct{ text string }

func (e *ptrErr) Error() string { return e.text }

type multi []error

func (multi) Error() string { return "multi" }

type wrap struct{ err error }

func (wrap) Error() string   { return "wrap" }
func (w wrap) Unwrap() error { return w.err }

type box[T any] struct{ V T }

func (b box[T]) Get() T   { return b.V }
func (b *box[T]) Ptr() *T { return &b.V }
func (b *box[T]) Nil() bool {
	return b == nil
}

type getter interface{ Get() int }

type outer struct{ *box[int] }

type valuer interface{ V() int }

type outerInt struct{ *myInt }

// num hides a constant from the compiler.
//
//go:noinline
func num(i int) int { return i }

// opaque hides a value and its dynamic type from the compiler, which would
// otherwise call a method directly and change the text of its panic.
//
//go:noinline
func opaque[T any](x T) T { return x }

// quo divides as T.
func quo[T ~int | ~int8 | ~int16 | ~int32 | ~int64 | ~uint | ~uint8 | ~uint16 | ~uint32 | ~uint64](x T, y int) int {
	return int(x / T(y))
}

// text runs a snippet and returns the value it gave to sink or the panic
// it ended with.
func text(f func(sink func(any))) (s string) {
	defer func() {
		switch v := recover().(type) {
		case nil:
		case runtime.Error:
			s = "panic runtime.Error " + v.Error()
		case error:
			s = "panic error " + v.Error()
		default:
			s = "panic " + result(v)
		}
	}()
	s = "no value"
	f(func(v any) { s = result(v) })
	return s
}

// result compares the complete scalar value and its dynamic type. Use
// the same encoding for values sent to sink and recovered panic values.
func result(v any) string {
	switch v := v.(type) {
	case nil:
		return "nil"
	case int:
		return "int " + strconv.Itoa(v)
	case byte:
		return "byte " + strconv.Itoa(int(v))
	case grade:
		return "grade " + strconv.Itoa(int(v))
	case myInt:
		return "myInt " + strconv.Itoa(int(v))
	case string:
		return "string " + v
	case levelName:
		return "levelName " + string(v)
	case bool:
		if v {
			return "bool true"
		}
		return "bool false"
	case error:
		return "error " + v.Error()
	default:
		return "another type"
	}
}

func check(s *schedtest.Scenario, want string, f func() string) {
	s.Go("", func(a *schedtest.Actor) {
		if got := f(); got != want {
			a.Fatal("got<" + got + ">")
		}
	})
}

// runModel returns the model's error for p, and whether it refused
// the program with a limitation.
func runModel(p program, want string) (refused bool, err error) {
	m, err := schedtest.CompileCase(want, p.setup)
	if err != nil {
		return true, err
	}
	_, err = m.Explore(schedtest.Options{})
	return errors.As(err, new(schedtest.Limitation)), err
}

// checkPatternCoverage fails if every program for a pattern was refused,
// because the test then compares nothing.
func checkPatternCoverage(t *testing.T, programs []program, accepted map[int]bool, last map[int]error) {
	for _, p := range programs {
		if !accepted[p.pattern] {
			accepted[p.pattern] = true
			t.Errorf("the model refused every program like\n\t%s\n%v", p.text, last[p.pattern])
		}
	}
}

func TestPrograms(t *testing.T) {
	accepted, last := map[int]bool{}, map[int]error{}
	refusals := 0
	for _, p := range programs {
		want := p.run()
		refused, err := runModel(p, want)
		if refused {
			refusals++
			last[p.pattern] = err
			if testing.Verbose() {
				line, _, _ := strings.Cut(err.Error(), "\n")
				t.Logf("refused\n\t%s\n%s", p.text, line)
			}
			continue
		}
		accepted[p.pattern] = true
		if err != nil {
			got := resultDiagnostic(err.Error())
			t.Errorf("%s\n\tGo:    %s\n\tmodel: %s", p.text, want, got)
		}
	}
	checkPatternCoverage(t, programs, accepted, last)
	t.Logf("%d programs, %d refused", len(programs), refusals)
}

func resultDiagnostic(msg string) string {
	if _, value, ok := strings.Cut(msg, "got<"); ok {
		if end := strings.LastIndex(value, ">"); end >= 0 {
			return value[:end]
		}
	}
	return msg
}

func TestResultDiagnostic(t *testing.T) {
	for msg, want := range map[string]string{"got<short": "got<short", "got<a>b>": "a>b", "failed": "failed"} {
		if got := resultDiagnostic(msg); got != want {
			t.Errorf("%q: got %q, want %q", msg, got, want)
		}
	}
}

const childEnv = "GOTEXTS_CRASH"

// TestCrashes compares the programs that end the process, which recover
// cannot stop. Each one runs in a process of its own.
func TestCrashes(t *testing.T) {
	if i, err := strconv.Atoi(os.Getenv(childEnv)); err == nil {
		crashes[i].run()
		time.Sleep(10 * time.Second) // for a crash in another goroutine
		return
	}
	message := regexp.MustCompile(`(?m)^(?:fatal error|panic): (.*?)(?: \[recovered.*)?$`)
	want := make([]string, len(crashes))
	var wg sync.WaitGroup
	for i := range crashes {
		wg.Go(func() {
			cmd := exec.Command(os.Args[0], "-test.run=^TestCrashes$")
			cmd.Env = append(os.Environ(), fmt.Sprintf("%s=%d", childEnv, i))
			output, _ := cmd.CombinedOutput()
			if m := message.FindSubmatch(output); m != nil {
				want[i] = string(m[1])
			}
		})
	}
	wg.Wait()
	accepted, last := map[int]bool{}, map[int]error{}
	for i, p := range crashes {
		if want[i] == "" {
			t.Errorf("%s\n\tdid not crash in Go", p.text)
			continue
		}
		refused, err := runModel(p, "no value")
		if refused {
			last[p.pattern] = err
			continue
		}
		accepted[p.pattern] = true
		if err == nil || !strings.Contains(err.Error(), want[i]) {
			t.Errorf("%s\n\tGo:    %s\n\tmodel: %v", p.text, want[i], err)
		}
	}
	checkPatternCoverage(t, crashes, accepted, last)
}

// TestDistinctResults keeps the comparison independent of any shortening
// used to display a mismatch.
func TestDistinctResults(t *testing.T) {
	prefix := strings.Repeat("a", 599)
	values := []any{byte('a'), byte('b'), int(1), myInt(1), grade(1), levelName("a"), "a", prefix + "x", prefix + "y"}
	seen := map[string]bool{}
	for _, x := range values {
		for _, s := range []string{
			text(func(sink func(any)) { sink(x) }),
			text(func(func(any)) { panic(x) }),
		} {
			if seen[s] {
				t.Errorf("lost %T in %.40q", x, s)
			}
			seen[s] = true
		}
	}
}

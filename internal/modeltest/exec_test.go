package modeltest

import (
	"context"
	"errors"
	"fmt"
	"math"
	"math/bits"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/loov/schedtest"
)

// TestLoopLocal checks that a struct local declared inside a loop reuses its
// stack slot, so the loop returns to states it has already visited.
func TestLoopLocal(t *testing.T) {
	type pair struct{ a, b int }
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		var mu sync.Mutex
		n := 0
		s.Go("loop", func(*schedtest.Actor) {
			for {
				var p pair
				mu.Lock()
				p.a = n
				mu.Unlock()
				n = p.a + p.b
			}
		})
		s.Go("other", func(*schedtest.Actor) {
			mu.Lock()
			n = 1
			mu.Unlock()
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	stats, err := m.Explore(schedtest.Options{MaxSteps: 200})
	if err != nil || !stats.Complete || stats.States > 20 {
		t.Fatalf("%+v %v", stats, err)
	}
}

// TestWaitGroupGoExtraDone checks that a negative counter from the implicit
// Done of WaitGroup.Go is reported as a fault instead of escaping Explore.
func TestWaitGroupGoExtraDone(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		s.Go("a", func(*schedtest.Actor) {
			var wg sync.WaitGroup
			wg.Go(func() { wg.Done() })
			wg.Wait()
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.Explore(schedtest.Options{})
	var fault schedtest.Fault
	if !errors.As(err, &fault) || !strings.HasSuffix(fault.Error(), ": sync: negative WaitGroup counter") {
		t.Fatalf("expected negative counter fault, got %v", err)
	}
}

// A library panic has a string payload like an explicit panic. Its
// diagnostic includes the message once, even across a deferred call.
func TestDeferredLibraryPanic(t *testing.T) {
	const want = "sync: negative WaitGroup counter"
	for _, tc := range []struct {
		setup  func(*schedtest.Scenario)
		suffix string
	}{
		{func(s *schedtest.Scenario) {
			s.Go("direct", func(*schedtest.Actor) {
				var wg sync.WaitGroup
				wg.Done()
			})
		}, ": " + want},
		{func(s *schedtest.Scenario) {
			s.Go("unwind", func(a *schedtest.Actor) {
				var wg sync.WaitGroup
				defer func() { a.Step("cleanup") }()
				wg.Done()
			})
		}, ": " + want},
		{func(s *schedtest.Scenario) {
			s.Go("deferred", func(*schedtest.Actor) {
				var wg sync.WaitGroup
				defer wg.Done()
			})
		}, ": " + want},
		{func(s *schedtest.Scenario) {
			s.Go("explicit", func(*schedtest.Actor) {
				defer func() {}()
				panic(want)
			})
		}, ": panic: " + want},
	} {
		m, err := (schedtest.ModelConfig{MaxInstructions: 10000}).Compile(tc.setup)
		if err != nil {
			t.Fatal(err)
		}
		_, err = m.Explore(schedtest.Options{})
		if fault, ok := errors.AsType[schedtest.Fault](err); !ok || !strings.HasSuffix(fault.Error(), tc.suffix) {
			t.Errorf("want suffix %q, got %v", tc.suffix, err)
		}
	}
}

func depth(n int) int {
	if n == 0 {
		return 0
	}
	return depth(n-1) + 1
}

// TestModelLimitation checks that a limit of the model is reported
// as a Limitation with a model prefix rather than as a scenario fault.
func TestModelLimitation(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		s.Go("deep", func(a *schedtest.Actor) { a.Step(strconv.Itoa(depth(200))) })
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.Explore(schedtest.Options{})
	if err == nil || !strings.Contains(err.Error(), "model: exec_test.go") || !strings.Contains(err.Error(), "call depth exceeds 128 frames") {
		t.Fatalf("expected model limitation, got %v", err)
	}
	var limit schedtest.Limitation
	if !errors.As(err, &limit) || errors.As(err, new(schedtest.Fault)) {
		t.Fatalf("expected Limitation and no Fault, got %#v", err)
	}
	if f, ok := errors.AsType[*schedtest.Failure](err); ok && f.Matches(err) {
		t.Fatal("a limitation must not match as a reproducible failure")
	}
}

// TestCancelFuncAsFunc checks that a CancelFunc converted to a plain
// function type still cancels its context when called.
func TestCancelFuncAsFunc(t *testing.T) {
	for name, setup := range map[string]func(*schedtest.Scenario){
		"AfterFunc": func(s *schedtest.Scenario) {
			ctx, cancel := context.WithCancel(context.Background())
			time.AfterFunc(time.Second, cancel)
			s.Go("wait", func(*schedtest.Actor) { <-ctx.Done() })
		},
		"WaitGroup.Go": func(s *schedtest.Scenario) {
			ctx, cancel := context.WithCancel(context.Background())
			s.Go("cancel", func(*schedtest.Actor) {
				var wg sync.WaitGroup
				wg.Go(cancel)
				wg.Wait()
			})
			s.Go("wait", func(*schedtest.Actor) { <-ctx.Done() })
		},
		"slice": func(s *schedtest.Scenario) {
			ctx, cancel := context.WithCancel(context.Background())
			s.Go("cancel", func(*schedtest.Actor) {
				for _, f := range []func(){cancel} {
					f()
				}
			})
			s.Go("wait", func(*schedtest.Actor) { <-ctx.Done() })
		},
	} {
		t.Run(name, func(t *testing.T) {
			schedtest.Check(t, setup, schedtest.Options{})
		})
	}
}

// TestOperatorSemantics runs operators whose results depend on the operand
// type rather than the raw register word.
func TestOperatorSemantics(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		s.Go("ops", func(a *schedtest.Actor) {
			big, small := uint64(1)<<63, uint64(1)
			if min(big, small) != small || max(big, small) != big {
				panic("unsigned min/max")
			}
			b, c := "b", "a"
			if min(b, c) != "a" || max(c, b) != "b" {
				panic("string min/max")
			}
			count := uint64(1) << 63
			if x := 1 << count; x != 0 {
				panic("left shift by huge count")
			}
			if y := -8 >> count; y != -1 {
				panic("right shift by huge count")
			}
			text := "hello"
			n := len(text) - 1
			if text[1] != 'e' || text[1:n] != "ell" || text[n:] != "o" {
				panic("string index or slice")
			}
			a.Step("done")
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Explore(schedtest.Options{}); err != nil {
		t.Fatal(err)
	}
}

type numberCase struct {
	F float32
	Z complex128
}

func squareNumber[T float32 | complex128](x T) T { return x * x }

func TestSpecialFloats(t *testing.T) {
	schedtest.ModelConfig{Mode: schedtest.ModelCompare}.Check(t, func(s *schedtest.Scenario) {
		zero := math.Copysign(0, -1)
		nan := math.NaN()
		s.Go("compare", func(a *schedtest.Actor) {
			sign := a.Choose("sign", 3) - 1
			inf := math.Inf(sign)
			if nan == nan || 1/zero != math.Inf(-1) || math.Copysign(-2, zero) != -2 {
				panic("special values")
			}
			if (inf < 0) != (sign < 0) || math.Copysign(inf, 1) != 1/(-zero) {
				panic("infinity")
			}
		})
	}, schedtest.Options{})
}

func TestFloatingPoint(t *testing.T) {
	cfg := schedtest.ModelConfig{Mode: schedtest.ModelCompare}
	m, err := cfg.CompileCase(numberCase{1.5, 2 + 3i}, func(s *schedtest.Scenario, in numberCase) {
		s.Go("numbers", func(a *schedtest.Actor) {
			f, z := in.F, in.Z
			z32 := complex(f, -f)
			r := float32(1 << 24)
			x := a.Choose("zero", 2)
			zero := float64(x - x)
			nan := zero / zero
			a.Step("keep")
			if squareNumber(f) != 2.25 || r+1 != r || int16(2*f) != 3 || float32(uint64(f)) != 1 {
				panic("float32")
			}
			if squareNumber(z) != -5+12i || real(z32) != f || imag(z32) != -f || -z32/z32 != -1 || complex64(z) != 2+3i {
				panic("complex")
			}
			if nan == nan || nan <= zero || nan >= zero || [1]any{nan} == [1]any{nan} || [1]float64{zero} != [1]float64{-zero} {
				panic("equality")
			}
			if 1/min(zero, -zero) >= 0 || 1/max(-zero, zero) <= 0 || min(zero, nan) == zero || max(nan, zero) == zero {
				panic("min/max")
			}
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	m.Search(t, schedtest.Options{})
}

// TestUnmodeledLibraryCall checks that library calls the model does not
// implement fail at load instead of when an actor reaches them.
func TestUnmodeledLibraryCall(t *testing.T) {
	for name, setup := range map[string]func(*schedtest.Scenario){
		"time.Duration.String": func(s *schedtest.Scenario) {
			s.Go("duration", func(a *schedtest.Actor) { a.Step(time.Duration(a.Choose("d", 2)).String()) })
		},
		"Actor.Ready": func(s *schedtest.Scenario) {
			s.Go("ready", func(a *schedtest.Actor) {
				if a.Ready() {
					a.Step("ready")
				}
			})
		},
		"Actor.Await": func(s *schedtest.Scenario) {
			s.Go("await", func(a *schedtest.Actor) { a.Await("wait", func() int { return 1 }) })
		},
	} {
		t.Run(name, func(t *testing.T) {
			m, err := schedtest.Compile(setup)
			if err == nil {
				_, err = m.Explore(schedtest.Options{})
				t.Fatalf("expected load error, got %v", err)
			}
			t.Log(err)
		})
	}
}

// TestGoModeledCall starts each modeled call that a go statement can run
// directly and checks that the effect reaches the waiting actor.
func TestGoModeledCall(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		ctx, cancel := context.WithCancel(context.Background())
		cause, cancelCause := context.WithCancelCause(context.Background())
		stop := context.AfterFunc(ctx, func() {})
		var wg sync.WaitGroup
		var mu sync.Mutex
		wg.Add(1)
		s.Go("start", func(*schedtest.Actor) {
			mu.Lock()
			go stop()
			go cancel()
			go cancelCause(nil)
			go wg.Done()
			go mu.Unlock()
		})
		s.Go("wait", func(*schedtest.Actor) {
			<-ctx.Done()
			<-cause.Done()
			wg.Wait()
			mu.Lock()
			defer mu.Unlock()
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Explore(schedtest.Options{}); err != nil {
		t.Fatal(err)
	}
}

func panicInt(s *schedtest.Scenario) {
	s.Go("p", func(a *schedtest.Actor) { panic(a.Choose("n", 1) + 42) })
}

func panicBool(s *schedtest.Scenario) {
	s.Go("p", func(a *schedtest.Actor) { panic(a.Choose("n", 1) == 0) })
}

func panicError(s *schedtest.Scenario) {
	s.Go("p", func(*schedtest.Actor) { panic(errors.New("boom")) })
}

// TestPanicValue checks that a panic reports the value as Go prints it
// rather than the SSA operand.
func TestPanicValue(t *testing.T) {
	for want, setup := range map[string]func(*schedtest.Scenario){
		"panic: 42\n":   panicInt,
		"panic: true\n": panicBool,
		"panic: boom\n": panicError,
	} {
		m, err := schedtest.Compile(setup)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := m.Explore(schedtest.Options{}); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("expected %q, got %v", want, err)
		}
	}
}

// TestModelLimitKinds checks that the model's instruction and
// allocation limits come back as a Limitation, and that a Go runtime
// panic the scenario would also raise natively comes back as a Fault.
func TestModelLimitKinds(t *testing.T) {
	for _, test := range []struct {
		name  string
		setup func(*schedtest.Scenario)
		limit bool
		text  string
	}{
		{"instructions", func(s *schedtest.Scenario) {
			s.Go("a", func(a *schedtest.Actor) {
				n := 0
				for i := range 3 << 20 {
					n += i
				}
				a.Step(strconv.Itoa(n))
			})
		}, true, "no scheduling point within"},
		{"allocation", func(s *schedtest.Scenario) {
			s.Go("a", func(a *schedtest.Actor) {
				total := 0
				for range 40 {
					total += len(make([]int, 1<<16))
				}
				a.Step(strconv.Itoa(total))
			})
		}, true, "allocation limit"},
		{"Repeat", func(s *schedtest.Scenario) {
			s.Go("a", func(a *schedtest.Actor) { a.Step(strings.Repeat("ab", 1<<26)) })
		}, true, "strings.Repeat exceeds model allocation limit"},
		{"ReplaceAll", func(s *schedtest.Scenario) {
			s.Go("a", func(a *schedtest.Actor) {
				a.Step(strings.ReplaceAll(strings.Repeat("a", 1<<13), "", strings.Repeat("b", 1<<14)))
			})
		}, true, "strings.ReplaceAll exceeds model allocation limit"},
		{"Replace", func(s *schedtest.Scenario) {
			s.Go("a", func(a *schedtest.Actor) {
				a.Step(strings.Replace(strings.Repeat("a", 1<<13), "a", strings.Repeat("b", 1<<14), -1))
			})
		}, true, "strings.Replace exceeds model allocation limit"},
		{"Join", func(s *schedtest.Scenario) {
			s.Go("a", func(a *schedtest.Actor) {
				a.Step(strings.Join(make([]string, 1<<10), strings.Repeat("x", 1<<17)))
			})
		}, true, "strings.Join exceeds model allocation limit"},
		{"concatenation", func(s *schedtest.Scenario) {
			s.Go("a", func(a *schedtest.Actor) {
				text := "a"
				for range 27 {
					text += text
				}
				a.Step(text)
			})
		}, true, "string concatenation exceeds model allocation limit"},
		{"Sprint", func(s *schedtest.Scenario) {
			s.Go("a", func(a *schedtest.Actor) {
				x := strings.Repeat("x", 1<<25)
				a.Step(fmt.Sprint(x, x, x))
			})
		}, true, "fmt operand text exceeds model allocation limit"},
		{"Sprintln", func(s *schedtest.Scenario) {
			s.Go("a", func(a *schedtest.Actor) {
				x := strings.Repeat("x", 1<<25)
				a.Step(fmt.Sprintln(x, x))
			})
		}, true, "a string exceeds model allocation limit"},
		{"Sprintf", func(s *schedtest.Scenario) {
			s.Go("a", func(a *schedtest.Actor) {
				a.Step(fmt.Sprintf("%x", strings.Repeat("x", 1<<26)))
			})
		}, true, "a string exceeds model allocation limit"},
		{"Errorf", func(s *schedtest.Scenario) {
			s.Go("a", func(a *schedtest.Actor) {
				err := errors.New("x")
				for range 40 {
					err = fmt.Errorf("%w %v", err, err)
				}
				a.Step("done")
			})
		}, true, "exceeds model allocation limit"},
		{"errors.Join", func(s *schedtest.Scenario) {
			s.Go("a", func(a *schedtest.Actor) {
				err := errors.New(strings.Repeat("x", 1<<16))
				for range 40 {
					err = errors.Join(err, err)
				}
				a.Step(err.Error())
			})
		}, true, "errors.Join exceeds model allocation limit"},
		{"ToUpper", func(s *schedtest.Scenario) {
			s.Go("a", func(a *schedtest.Actor) {
				// The upper case of this letter takes one more byte.
				a.Step(strings.ToUpper(strings.Repeat("\u0250", 1<<25)))
			})
		}, true, "a string exceeds model allocation limit"},
		{"Split", func(s *schedtest.Scenario) {
			s.Go("a", func(a *schedtest.Actor) {
				a.Step(strings.Split(strings.Repeat("x", 1<<26), "")[0])
			})
		}, true, "model allocation limit exceeded"},
		{"SplitN", func(s *schedtest.Scenario) {
			s.Go("a", func(a *schedtest.Actor) {
				a.Step(strings.SplitN(strings.Repeat("x", 1<<26), "", -1)[0])
			})
		}, true, "model allocation limit exceeded"},
		{"Fields", func(s *schedtest.Scenario) {
			s.Go("a", func(a *schedtest.Actor) {
				a.Step(strings.Fields(strings.Repeat("x ", 1<<25))[0])
			})
		}, true, "model allocation limit exceeded"},
		{"goroutines", func(s *schedtest.Scenario) {
			s.Go("a", func(a *schedtest.Actor) {
				ctx, cancel := context.WithCancel(context.Background())
				for range 9 {
					context.AfterFunc(ctx, func() {})
				}
				cancel()
				a.Fatal("ran on past the limit")
			})
		}, true, "exceeded 8 concurrent goroutines"},
		{"Div64", func(s *schedtest.Scenario) {
			s.Go("a", func(a *schedtest.Actor) {
				hi := uint64(5)
				q, _ := bits.Div64(hi, 0, 3)
				a.Step(strconv.Itoa(int(q)))
			})
		}, false, "runtime error: integer overflow"},
	} {
		t.Run(test.name, func(t *testing.T) {
			m, err := schedtest.Compile(test.setup)
			if err != nil {
				t.Fatal(err)
			}
			_, err = m.Explore(schedtest.Options{})
			_, limit := errors.AsType[schedtest.Limitation](err)
			_, fault := errors.AsType[schedtest.Fault](err)
			if err == nil || !strings.Contains(err.Error(), test.text) || limit != test.limit || fault == test.limit {
				t.Fatalf("got limitation=%v fault=%v: %v", limit, fault, err)
			}
		})
	}
}

// spinner breaks the instruction limit in its invariant unless idle.
//
//schedtest:invariant s.idle()
type spinner struct{ busy bool }

func (s *spinner) idle() bool {
	for s.busy {
	}
	return true
}

// TestSetupLimitKinds checks that Compile keeps the kind of a failure in
// setup and in the type invariants that run after it.
func TestSetupLimitKinds(t *testing.T) {
	for name, test := range map[string]struct {
		setup func(*schedtest.Scenario)
		limit bool
		text  string
	}{
		"setup": {func(s *schedtest.Scenario) {
			n := 0
			for range 40 {
				n += len(make([]int, 1<<16))
			}
			s.Go("a", func(a *schedtest.Actor) { a.Step(strconv.Itoa(n)) })
		}, true, "allocation limit exceeded"},
		"invariant": {func(s *schedtest.Scenario) {
			x := &spinner{busy: true}
			s.Go("a", func(*schedtest.Actor) { x.busy = false })
		}, true, "model: after setup: exec_test.go:"},
		"panic": {func(s *schedtest.Scenario) {
			var p *spinner
			p.busy = true
			s.Go("a", func(*schedtest.Actor) {})
		}, false, "nil pointer dereference"},
	} {
		_, err := schedtest.Compile(test.setup)
		if err == nil || !strings.Contains(err.Error(), test.text) || errors.As(err, new(schedtest.Limitation)) != test.limit {
			t.Errorf("%s: %#v", name, err)
		}
	}
}

func applyInt(f func(int) string, n int) string { return f(n) }

// TestIntrinsicFunctionValue checks that a model intrinsic used as a
// function value is rejected when the model loads. The model runs
// intrinsics only as the callee of a call, defer or go statement.
func TestIntrinsicFunctionValue(t *testing.T) {
	_, err := schedtest.Compile(func(s *schedtest.Scenario) {
		s.Go("a", func(a *schedtest.Actor) {
			a.Step(applyInt(strconv.Itoa, a.Choose("n", 2)))
		})
	})
	if err == nil || !strings.Contains(err.Error(), "strconv.Itoa") || !strings.Contains(err.Error(), "function value") {
		t.Fatalf("expected load error for strconv.Itoa as a function value, got %v", err)
	}
}

func halve(f float64) {}

// TestDeadFloatConstant checks that a float constant in a branch that
// never runs does not stop the function around it.
func TestDeadFloatConstant(t *testing.T) {
	schedtest.Check(t, func(s *schedtest.Scenario) {
		s.Go("", func(a *schedtest.Actor) {
			const debug = false
			if debug {
				halve(1.5)
			}
			a.Step("x")
		})
	}, schedtest.Options{})
}

// A discarded box still evaluates its operand, including any calls.
func TestDiscardedInterface(t *testing.T) {
	schedtest.Check(t, func(s *schedtest.Scenario) {
		s.Go("discard", func(*schedtest.Actor) {
			n := 0
			f := func() bool { n++; return true }
			var box any
			for i := range 3 {
				box = i
				box = true && f()
			}
			_ = box
			if n != 3 {
				panic("lost call")
			}
		})
	}, schedtest.Options{})
}

func TestZeroSizeSlice(t *testing.T) {
	type empty struct{ X [0]int }
	schedtest.ModelConfig{Mode: schedtest.ModelCompare}.Check(t, func(s *schedtest.Scenario) {
		s.Go("huge", func(a *schedtest.Actor) {
			n := int(^uint(0)>>1) - a.Choose("length", 2)
			x := make([]empty, n)
			x[n-1] = empty{}
			tail := x[n-2:]
			a.Step("last")
			if len(tail) != 2 || tail[1] != (empty{}) || copy(x, x) != n {
				panic("lost slice")
			}
			clear(x)
			y := append([]empty(nil), x...)
			if cap(y) != n || len(y) != n {
				panic("wrong capacity")
			}
			panicProgram(a, "runtime runtime error: growslice: len out of range", func() { _ = append(x, y...) })
		})
	}, schedtest.Options{})
}

func TestModelBudgets(t *testing.T) {
	setup := func(s *schedtest.Scenario) {
		s.Go("recursive", func(*schedtest.Actor) {
			n := depth(256)
			if n != 256 {
				panic("truncated recursion")
			}
			for range 8 {
				_ = make([]int, n)
			}
		})
	}
	for _, cfg := range []schedtest.ModelConfig{
		{MaxCallDepth: 512}, {MaxCallDepth: 512, MaxInstructions: 100}, {MaxCallDepth: 512, MaxHeapWords: 100},
	} {
		m, err := cfg.Compile(setup)
		if err != nil {
			t.Fatal(err)
		}
		_, err = m.Explore(schedtest.Options{})
		if cfg.MaxInstructions == 0 && cfg.MaxHeapWords == 0 {
			if err != nil {
				t.Fatal(err)
			}
		} else if !errors.As(err, new(schedtest.Limitation)) {
			t.Fatalf("%+v: %v", cfg, err)
		}
	}
}

func checkArrayAlias[T any](a *[2]T, actor *schedtest.Actor) {
	s := a[:]
	tail := a[1:]
	p := &a[1]
	actor.Step("aliases")
	if p != &s[1] || p != &tail[0] || p != &s[1:][0] {
		panic("lost array element identity")
	}
}

func TestArraySliceAddresses(t *testing.T) {
	type empty = [0]int
	schedtest.ModelConfig{Mode: schedtest.ModelCompare}.Check(t, func(s *schedtest.Scenario) {
		var a [2]struct{}
		s.Go("aliases", func(actor *schedtest.Actor) {
			checkArrayAlias(&a, actor)
			checkArrayAlias(new([2]empty), actor)
			checkArrayAlias(new([2]int), actor)
		})
	}, schedtest.Options{})
}

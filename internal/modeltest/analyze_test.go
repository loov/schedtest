package modeltest

import (
	"strconv"
	"strings"
	"testing"
	"unsafe"

	"github.com/loov/schedtest"
)

// externalCode calls a library function outside the model's supported set.
func externalCode() string { return strconv.FormatInt(42, 16) }

// fixedCode stands in for strconv.FormatInt and checks that the original argument
// reaches the replacement.
func fixedCode(n int64, base int) string {
	if n != 42 || base != 16 {
		panic("unexpected input")
	}
	return "fixed"
}

var sharedCounter int

// TestPreflight checks that analysis reports unsupported operations even
// inside conditional branches.
func TestPreflight(t *testing.T) {
	// The model cannot see this write, so it rejects the global.
	sharedCounter = 0
	_, err := schedtest.Compile(func(s *schedtest.Scenario) {
		s.Go("bad", func(a *schedtest.Actor) {
			if a.Index() > 0 {
				sharedCounter++
				_ = externalCode()
			}
			go println("unsupported")
		})
	})
	if err == nil {
		t.Fatal("missing errors")
	}
	for _, want := range []string{"analyze_test.go:", "externalCode", "strconv.FormatInt", "mutable global", "sharedCounter", "unsupported instruction", "→"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("missing %q: %v", want, err)
		}
	}
}

// TestReplacement checks that the model redirects the library call and
// preserves its argument.
func TestReplacement(t *testing.T) {
	setup := func(s *schedtest.Scenario) {
		s.Go("read", func(*schedtest.Actor) {
			if externalCode() != fixedCode(42, 16) {
				panic("unexpected result")
			}
		})
	}
	cfg := schedtest.ModelConfig{Mode: schedtest.ModelCompare, Replace: map[string]string{"strconv.FormatInt": "fixedCode"}}
	m, err := cfg.Compile(setup)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Explore(schedtest.Options{}); err != nil {
		t.Fatal(err)
	}
	if _, err := schedtest.Compile(setup); err == nil {
		t.Fatal("state leaked across compilations")
	}
	cfg.Replace["strconv.FormatInt"] = "externalCode"
	if _, err := cfg.Compile(setup); err == nil || !strings.Contains(err.Error(), "signature") {
		t.Fatal(err)
	}
}

// lazyLog evaluates the message callback only when logging is enabled.
func lazyLog(enabled bool, f func() string) {
	if enabled {
		_ = f()
	}
}

// disabledLog captures the message in a branch eliminated by a constant
// condition.
func disabledLog(f func() string) {
	const enabled = false
	if enabled {
		lazyLog(true, func() string { return f() })
	}
}

// TestUnusedCallback distinguishes an unreachable formatting callback from one
// that invokes unsupported code.
func TestUnusedCallback(t *testing.T) {
	schedtest.ModelConfig{}.Check(t, unusedLogCallback, schedtest.Options{})
	_, err := schedtest.Compile(func(s *schedtest.Scenario) {
		s.Go("", func(*schedtest.Actor) { lazyLog(true, func() string { return externalCode() }) })
	})
	if err == nil || !strings.Contains(err.Error(), "strconv.FormatInt") {
		t.Fatal(err)
	}
}

func unusedLogCallback(s *schedtest.Scenario) {
	n := 1
	s.Go("", func(*schedtest.Actor) { disabledLog(func() string { return strconv.FormatInt(int64(n), 16) }) })
}

// TestGoroutinesRange reports an out-of-range bound once rather than once
// per go statement.
func TestGoroutinesRange(t *testing.T) {
	_, err := (schedtest.ModelConfig{Goroutines: 2000}).Compile(func(s *schedtest.Scenario) {
		s.Go("spawn", func(*schedtest.Actor) {
			go func() {}()
			go func() {}()
		})
	})
	if err == nil || strings.Count(err.Error(), "Goroutines") != 1 {
		t.Fatal(err)
	}
}

// TestPointerCasts accepts one pointer type behind unsafe.Pointer and
// rejects a second, which the model cannot represent in the same words.
func TestPointerCasts(t *testing.T) {
	_, err := schedtest.Compile(func(s *schedtest.Scenario) {
		var x int
		s.Go("cast", func(*schedtest.Actor) {
			p := (*int)(unsafe.Pointer(&x))
			q := (*int32)(unsafe.Pointer(&x))
			*p, *q = 1, 2
		})
	})
	if err == nil || !strings.Contains(err.Error(), "single pointer type") {
		t.Fatal(err)
	}
}

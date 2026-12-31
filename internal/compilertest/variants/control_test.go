package variants

import (
	"errors"
	"os"
	"runtime"
	"strings"
	"testing"

	"github.com/loov/schedtest"
)

func wait(n int)              { panic("must not execute") }
func forwardWait[T ~int](n T) { wait(int(n)) }
func blocked(key string)      { _ = os.Getenv(key) }

func controls(s *schedtest.Scenario) {
	s.Go("worker", func(a *schedtest.Actor) {
		for range 2 {
			forwardWait(a.Choose("pick", 2))
		}
		runtime.Gosched()
		if a.Choose("deny", 2) == 1 {
			blocked("HOME")
		}
	})
}

func delay()  { panic("not replaced") }
func resume() { runtime.Gosched() }

func mixed(s *schedtest.Scenario) {
	s.Go("worker", func(a *schedtest.Actor) {
		delay()
		if a.Choose("deny", 2) == 1 {
			resume()
		}
	})
}

func useResult(s *schedtest.Scenario) {
	s.Go("worker", func(a *schedtest.Actor) {
		if os.Getenv("X") == "" {
			a.Step("empty")
		}
	})
}

func TestControls(t *testing.T) {
	cfg := schedtest.ModelConfig{Yield: []string{"variants.wait"}, Reject: []string{"os.Getenv"}}
	redirect := schedtest.ModelConfig{Replace: map[string]string{"variants.delay": schedtest.Replacement(resume)}, Reject: []string{"variants.resume"}}
	bad := schedtest.ModelConfig{Reject: []string{"os.Getenv"}}
	schedtest.RunWithVariants(t, []schedtest.ModelConfig{cfg, redirect, bad}, func(t *testing.T) {
		denied, err := bad.Compile(useResult)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := denied.Explore(schedtest.Options{}); err == nil || !strings.Contains(err.Error(), "unexpected call to os.Getenv") || !strings.Contains(err.Error(), "control_test.go:") {
			t.Fatal(err)
		}
		m, err := redirect.Compile(mixed)
		if err != nil {
			t.Fatal(err)
		}
		state := m.Initial
		for _, label := range []string{"worker", "yield", "deny"} {
			if got, _ := m.Offer(state, 0); got != label {
				t.Fatal(got, label)
			}
			state = m.Resume(state, schedtest.Choice{Label: label})
		}
		if err := m.Check(state); err != nil {
			t.Fatal(err)
		}
		cfg.Yield = append(cfg.Yield, "variants.wait")
		checkControls(t, cfg)
		cfg.Reject = nil
		if _, err := cfg.Compile(controls); err == nil {
			t.Fatal("missing rejection silently reused")
		}
	})
}

func checkControls(t *testing.T, cfg schedtest.ModelConfig) {
	for _, mode := range []schedtest.ModelMode{schedtest.ModelOptimized, schedtest.ModelReference, schedtest.ModelCompare} {
		cfg.Mode = mode
		m, err := cfg.Compile(controls)
		if err != nil {
			t.Fatal(mode, err)
		}
		for arm := range 2 {
			state := m.Initial
			var path []schedtest.Choice
			for i, want := range []string{"worker", "pick", "yield", "pick", "yield", "yield", "deny"} {
				label, n := m.Offer(state, 0)
				if label != want || n != []int{1, 2, 1, 2, 1, 1, 2}[i] {
					t.Fatal(mode, i, label, n)
				}
				c := schedtest.Choice{Label: label}
				if want == "deny" {
					c.Variant = arm
				}
				state = m.Resume(state, c)
				path = append(path, c)
			}
			_, err = m.Explore(schedtest.Options{Schedule: schedtest.Schedule(path)})
			if arm == 0 {
				if err != nil {
					t.Fatal(mode, err)
				}
			} else if f, ok := errors.AsType[*schedtest.Failure](err); !ok || f.Cause != m.Check(state) || !strings.Contains(f.Cause.Error(), "blocked: unexpected call to os.Getenv") {
				t.Fatal(mode, err)
			}
		}
	}
}

package variants

import (
	"errors"
	"os"
	"runtime"
	"strings"
	"testing"

	st "github.com/loov/schedtest"
)

func wait(n int)              { panic("must not execute") }
func forwardWait[T ~int](n T) { wait(int(n)) }
func blocked()                { _ = os.Getenv("HOME") }

func controls(s *st.Scenario) {
	s.Go("worker", func(a *st.Actor) {
		for range 2 {
			forwardWait(a.Choose("pick", 2))
		}
		runtime.Gosched()
		if a.Choose("deny", 2) == 1 {
			blocked()
		}
	})
}

func delay()  { panic("not replaced") }
func resume() { runtime.Gosched() }

func mixed(s *st.Scenario) {
	s.Go("worker", func(a *st.Actor) {
		delay()
		if a.Choose("deny", 2) == 1 {
			resume()
		}
	})
}

func useResult(s *st.Scenario) {
	s.Go("worker", func(a *st.Actor) {
		if os.Getenv("X") == "" {
			a.Step("empty")
		}
	})
}

func TestControls(t *testing.T) {
	cfg := st.ModelConfig{Yield: []string{"variants.wait"}, Reject: []string{"os.Getenv"}}
	redirect := st.ModelConfig{Replace: map[string]string{"variants.delay": st.Replacement(resume)}, Reject: []string{"variants.resume"}}
	bad := st.ModelConfig{Reject: []string{"os.Getenv"}}
	st.RunTestWithVariants(t, []st.ModelConfig{cfg, redirect, bad}, func(t *testing.T) {
		denied, err := bad.Compile(useResult)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := denied.Explore(st.Options{}); err == nil || !strings.Contains(err.Error(), "unexpected call to os.Getenv") || !strings.Contains(err.Error(), "control_test.go:") {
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
			state = m.Resume(state, st.Choice{Label: label})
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

func TestControlModel(t *testing.T) {
	checkControls(t, st.ModelConfig{Interpret: true, Yield: []string{"variants.wait"}, Reject: []string{"os.Getenv"}})
}

func checkControls(t *testing.T, cfg st.ModelConfig) {
	for _, mode := range []st.ModelMode{st.ModelOptimized, st.ModelReference, st.ModelCompare} {
		cfg.Mode = mode
		m, err := cfg.Compile(controls)
		if err != nil {
			t.Fatal(mode, err)
		}
		for arm := range 2 {
			state := m.Initial
			var path []st.Choice
			for i, want := range []string{"worker", "pick", "yield", "pick", "yield", "yield", "deny"} {
				label, n := m.Offer(state, 0)
				if label != want || n != []int{1, 2, 1, 2, 1, 1, 2}[i] {
					t.Fatal(mode, i, label, n)
				}
				c := st.Choice{Label: label}
				if want == "deny" {
					c.Variant = arm
				}
				state = m.Resume(state, c)
				path = append(path, c)
			}
			_, err = m.Explore(st.Options{Schedule: st.Schedule(path)})
			if arm == 0 {
				if err != nil {
					t.Fatal(mode, err)
				}
			} else if f, ok := errors.AsType[*st.Failure](err); !ok || f.Cause != m.Check(state) || !strings.Contains(f.Cause.Error(), "blocked: unexpected call to os.Getenv") {
				t.Fatal(mode, err)
			}
		}
	}
}

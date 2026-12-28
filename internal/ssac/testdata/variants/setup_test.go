package variants

import (
	"strconv"
	"strings"
	"testing"

	st "github.com/loov/schedtest"
)

func setup(s *st.Scenario) {
	s.Go("actor", func(a *st.Actor) { a.Choose("pick", count()) })
}

func counter(s *st.Scenario) {
	n := 0
	s.Go("actor", func(a *st.Actor) { n = count(); a.Choose("pick", n) })
}

func withInput(s *st.Scenario, n int) {
	s.Go("actor", func(a *st.Actor) { a.Choose("pick", count()+n) })
}

func three() int           { return 3 }
func four() int            { return 4 }
func use(f func() int) int { return f() }

func indirect(s *st.Scenario) {
	s.Go("actor", func(a *st.Actor) { a.Choose("pick", use(count)) })
}

func unsupported() int { return len([][]int{{1}}) }
func rescued(s *st.Scenario) {
	s.Go("actor", func(a *st.Actor) { a.Choose("pick", unsupported()) })
}

func checkHost(t *testing.T, want int) {
	t.Helper()
	if got := count(); got != want {
		t.Fatalf("host count = %d, want %d", got, want)
	}
	got := st.Check(t, setup, st.Options{})
	if !got.Complete || got.Runs != want {
		t.Fatal("default setup", got)
	}
}

func overlay(src string) st.ModelConfig {
	return st.ModelConfig{Overlay: map[string][]byte{"count.go": []byte(src)}}
}
func replace(fn func() int) st.ModelConfig {
	return st.ModelConfig{Replace: map[string]string{"variants.count": st.Replacement(fn)}}
}
func TestVariants(t *testing.T) {
	first := overlay("package variants\nimport \"strconv\"\nfunc count() int {return strconv.IntSize/32+3}\n")
	second := overlay("package variants\nimport \"math/bits\"\nfunc count() int {return bits.UintSize/32+7}\n")
	combined := first
	combined.Replace = replace(three).Replace
	configs := []st.ModelConfig{first, second, replace(three), replace(four), combined}
	st.RunTestWithVariants(t, configs, func(t *testing.T) {
		checkHost(t, 2)
		for i, want := range []int{strconv.IntSize/32 + 3, strconv.IntSize/32 + 7, 3, 4, 3} {
			t.Run(strconv.Itoa(i), func(t *testing.T) {
				t.Parallel()
				cfg := configs[i]
				for _, mode := range []st.ModelMode{st.ModelOptimized, st.ModelReference, st.ModelCompare} {
					cfg.Mode = mode
					got := cfg.Check(t, setup, st.Options{})
					if !got.Complete || got.Runs != want {
						t.Fatal(mode, got)
					}
					m, err := st.CompileCaseWithConfig(cfg, 1, withInput)
					if err != nil {
						t.Fatal(mode, err)
					}
					got, err = m.Explore(st.Options{})
					if err != nil || !got.Complete || got.Runs != want+1 {
						t.Fatal(mode, got, err)
					}
				}
			})
		}
		cfg := overlay("package variants\nfunc count() int {return 9}\n")
		if _, err := cfg.Compile(setup); err == nil || !strings.Contains(err.Error(), "undeclared source variant") {
			t.Fatal(err)
		}
		if _, err := replace(three).Compile(indirect); err == nil || !strings.Contains(err.Error(), "direct call") {
			t.Fatal(err)
		}
	})
}

func TestReplacements(t *testing.T) {
	shared := replace(four)
	shared.SharedMemory = true
	rescue := st.ModelConfig{Replace: map[string]string{"variants.unsupported": st.Replacement(three)}}
	st.RunTestWithVariants(t, []st.ModelConfig{shared, rescue}, func(t *testing.T) {
		checkHost(t, 2)
		if _, err := replace(four).Compile(setup); err == nil {
			t.Fatal("undeclared ordinary variant")
		}
		if got := shared.Check(t, counter, st.Options{}); got.Runs != 4 {
			t.Fatal(got)
		}
		if _, err := st.Compile(rescued); err == nil {
			t.Fatal("default unexpectedly compiled")
		}
		if got := rescue.Check(t, rescued, st.Options{}); got.Runs != 3 {
			t.Fatal(got)
		}
	})
}

func TestOrdinary(t *testing.T) {
	st.RunTest(t, func(t *testing.T) {
		checkHost(t, 2)
		if _, err := replace(three).Compile(setup); err == nil {
			t.Fatal("leaked variant")
		}
	})
}

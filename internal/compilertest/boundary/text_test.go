package boundary_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/loov/schedtest"
)

func twice(s string) string { return s + s }

func inActor(s *schedtest.Scenario, text string) {
	s.Go("double", func(a *schedtest.Actor) {
		prefix := fmt.Sprintf("%d", 3)
		a.Step("pause")
		text = twice(text)
		if text != prefix+prefix {
			panic("wrong text")
		}
	})
}

func inCheck(s *schedtest.Scenario, text string) {
	s.Go("run", func(*schedtest.Actor) {})
	s.Invariant(func() bool { return text+text != "" })
}

func inSetup(s *schedtest.Scenario, text string) {
	x := text + text
	s.Go("run", func(*schedtest.Actor) {
		if x == "" {
			panic("empty")
		}
	})
}

func TestCaseTextLimit(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		// One byte beyond half the model's 64 MiB limit. No
		// scenario should allocate the doubled value.
		large := strings.Repeat("x", 1<<25+1)
		for _, setup := range []func(*schedtest.Scenario, string){inSetup, inActor, inCheck} {
			m, err := schedtest.CompileCase("3", setup)
			if err != nil {
				t.Fatal(err)
			}
			if got, err := m.Explore(schedtest.Options{Compact: true, Audit: true}); err != nil || !got.Complete {
				t.Fatal(got, err)
			}
		}
		if _, err := schedtest.CompileCase(large, inSetup); !errors.As(err, new(schedtest.Limitation)) {
			t.Fatal("setup", err)
		}
		for _, setup := range []func(*schedtest.Scenario, string){inActor, inCheck} {
			m, err := schedtest.CompileCase(large, setup)
			if err != nil {
				t.Fatal(err)
			}
			for _, opts := range []schedtest.Options{{}, {Compact: true, Audit: true}} {
				if got, err := m.Explore(opts); got.Complete || !errors.As(err, new(schedtest.Limitation)) {
					t.Fatal(opts, got, err)
				}
			}
		}
	})
}

func TestStringSnapshot(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		for _, shared := range []bool{false, true} {
			cfg := schedtest.ModelConfig{Mode: schedtest.ModelCompare, SharedMemory: shared}
			m, err := cfg.Compile(func(s *schedtest.Scenario) {
				var bytes [129]byte
				runes := []rune{'a', 'β', -1}
				s.Go("copy", func(a *schedtest.Actor) {
					bytes[64] = 'x'
					left := string(bytes[63:65])
					right := string(runes[1:])
					a.Step("copied")
					bytes[64] = 'y'
					runes[1] = 'z'
					if left != "\x00x" || right != "β\uFFFD" {
						panic("lost string copy")
					}
				})
			})
			if err != nil {
				t.Fatal(err)
			}
			if got, err := m.Explore(schedtest.Options{Exhaustive: true}); err != nil || !got.Complete || got.Runs != 1 {
				t.Fatal(got, err)
			}
		}
	})
}

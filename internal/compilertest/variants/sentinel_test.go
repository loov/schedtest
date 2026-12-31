package variants

import (
	"errors"
	"io/fs"
	"os"
	"testing"

	"github.com/loov/schedtest"
)

var (
	firstError  = errors.New("same")
	aliasError  = firstError
	secondError = errors.New("same")
	emptyError  error
)

func isAlias[T ~int](n T) bool {
	return errors.Is(aliasError, firstError) && firstError != nil && emptyError == nil && n >= 0
}

func identities(s *schedtest.Scenario) {
	s.Go("worker", func(a *schedtest.Actor) {
		same := os.ErrNotExist == fs.ErrNotExist
		a.Step("hold")
		for i := range 2 {
			if !same || !isAlias(i) || !errors.Is(os.ErrNotExist, fs.ErrNotExist) || errors.Is(firstError, secondError) || emptyError != nil || firstError == secondError {
				panic("sentinel identity")
			}
		}
	})
}

func useMethod(s *schedtest.Scenario) {
	s.Go("method", func(a *schedtest.Actor) { a.Step(firstError.Error()) })
}

func TestSentinels(t *testing.T) {
	cfg := schedtest.ModelConfig{Sentinels: []string{"os.ErrNotExist", "io/fs.ErrNotExist", "variants.emptyError", "variants.aliasError", "variants.firstError", "variants.secondError"}}
	shared := cfg
	shared.SharedMemory = true
	edited := cfg
	edited.Replace = replace(three).Replace
	schedtest.RunWithVariants(t, []schedtest.ModelConfig{cfg, shared, edited}, func(t *testing.T) {
		cfg.Mode = schedtest.ModelCompare
		cfg.Check(t, identities, schedtest.Options{})
		for _, c := range []schedtest.ModelConfig{cfg, shared} {
			if got := c.Check(t, setup, schedtest.Options{}); got.Runs != 2 {
				t.Fatal(got)
			}
		}
		if got := edited.Check(t, setup, schedtest.Options{}); got.Runs != 3 {
			t.Fatal(got)
		}
		if m, err := cfg.CompileCase(2, withInput); err != nil {
			t.Fatal(err)
		} else if got := m.Search(t, schedtest.Options{}); got.Runs != 4 {
			t.Fatal(got)
		}
		m, err := cfg.Compile(useMethod)
		if err != nil {
			t.Fatal(err)
		}
		next := m.Resume(m.Initial, schedtest.Choice{Label: "method"})
		if label, _ := m.Offer(next, 0); label != "same" {
			t.Fatal(label, m.Check(next))
		}
		cfg.Sentinels = cfg.Sentinels[1:]
		if _, err := cfg.Compile(identities); err == nil {
			t.Fatal("missing sentinel")
		}
	})
}

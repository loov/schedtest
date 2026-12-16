package modeltest

import (
	"testing"

	"github.com/loov/schedtest"
	"github.com/loov/schedtest/internal/modeltest/testdata/boundary"
)

// constantRead replaces the imported counter's Read method with a fixed
// result.
func constantRead(*boundary.Value) int32 { return 7 }

// TestImportedMethod checks that a replacement for Read leaves the imported
// Add method intact.
func TestImportedMethod(t *testing.T) {
	setup := func(s *schedtest.Scenario) {
		var v boundary.Value
		s.Go("", func(*schedtest.Actor) {
			if v.Add(1) != 1 || v.Read() != 7 {
				panic("unexpected value")
			}
		})
	}
	cfg := schedtest.ModelConfig{Mode: schedtest.ModelCompare, Replace: map[string]string{"github.com/loov/schedtest/internal/modeltest/testdata/boundary.Value.Read": schedtest.Replacement(constantRead)}}
	m, err := cfg.Compile(setup)
	if err != nil {
		t.Fatal(err)
	}
	m.Search(t, schedtest.Options{})
	m, err = schedtest.Compile(setup)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = m.Explore(schedtest.Options{}); err == nil {
		t.Fatal("replacement leaked into next compilation")
	}
}

// TestImportedInitializer checks that an imported package's closed channel and
// initialized integer are visible during setup.
func TestImportedInitializer(t *testing.T) {
	m, err := (schedtest.ModelConfig{Mode: schedtest.ModelCompare}).Compile(func(s *schedtest.Scenario) {
		s.Go("", func(*schedtest.Actor) {
			if _, ok := <-boundary.Ready(); ok || boundary.Limit() != 17 {
				panic("bad initializer")
			}
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	m.Search(t, schedtest.Options{})
}

package modeltest

import (
	"strings"
	"testing"

	"github.com/loov/schedtest"
	"github.com/loov/schedtest/internal/modeltest/testdata/boundary"
	"github.com/loov/schedtest/internal/modeltest/testdata/relay"
)

func defaultHook() int { return 1 }
func fastHook() int    { return 2 }

// hook is replaced by a helper that init calls, not by init itself.
var hook = defaultHook

// unset keeps its zero value.
var unset int

func init() {
	setupHook()
	boundary.Scale = 5
	boundary.SetDirect(fastHook)
	relay.Install()
	installGeneric[int]()
	configure(fastHook)
}

// configured is set through configure, from init and from a test.
var configured func() int

func configure(f func() int) { configured = f }

func installGeneric[T any]() { boundary.SetGeneric(fastHook) }

func setupHook() { hook = fastHook }

// TestInitHelperGlobal checks that the model rejects a function global that a
// helper called from init replaces, instead of running the declared value.
func TestInitHelperGlobal(t *testing.T) {
	_, err := schedtest.Compile(func(s *schedtest.Scenario) {
		s.Go("", func(*schedtest.Actor) {
			if hook() != 2 {
				panic("model ran the declared hook")
			}
		})
	})
	if err == nil || !strings.Contains(err.Error(), "modeltest.hook") {
		t.Fatal(err)
	}
}

// TestImporterInitGlobal checks that the model rejects a global that the
// initializer of an importing package overwrites.
func TestImporterInitGlobal(t *testing.T) {
	_, err := schedtest.Compile(func(s *schedtest.Scenario) {
		s.Go("", func(*schedtest.Actor) {
			if boundary.Scale != 5 {
				panic("model missed the importer's initializer")
			}
		})
	})
	if err == nil || !strings.Contains(err.Error(), "boundary.Scale") {
		t.Fatal(err)
	}
}

// TestZeroGlobal checks that a global no initializer writes reads as zero.
func TestZeroGlobal(t *testing.T) {
	schedtest.Check(t, func(s *schedtest.Scenario) {
		s.Go("", func(*schedtest.Actor) {
			if unset != 0 {
				panic("unset global")
			}
		})
	}, schedtest.Options{})
}

// rejectHook checks that the model rejects a scenario that calls a hook
// which an importer's initializer replaced, and names the hook. The hooks
// have a declared value as well, so the model does not know which of the
// two assignments runs last.
func rejectHook(t *testing.T, name string, setup func(*schedtest.Scenario)) {
	t.Helper()
	if _, err := schedtest.Compile(setup); err == nil || !strings.Contains(err.Error(), name) {
		t.Fatalf("want a rejection of %s, got %v", name, err)
	}
}

// TestImporterSetsUnexportedHook covers an unexported hook that an
// importer replaces through an exported setter.
func TestImporterSetsUnexportedHook(t *testing.T) {
	rejectHook(t, "boundary.direct", func(s *schedtest.Scenario) {
		s.Go("", func(*schedtest.Actor) {
			if boundary.Direct() != 2 {
				panic("model ran the declared hook")
			}
		})
	})
}

// TestIndirectImporterSetsHook covers a hook that a package replaces
// through a package it imports, without importing the hook's package.
func TestIndirectImporterSetsHook(t *testing.T) {
	rejectHook(t, "inner.hook", func(s *schedtest.Scenario) {
		s.Go("", func(*schedtest.Actor) {
			if relay.Hook() != 2 {
				panic("model ran the declared hook")
			}
		})
	})
}

// TestGenericInitSetsHook covers a hook that a generic function called
// from init replaces.
func TestGenericInitSetsHook(t *testing.T) {
	rejectHook(t, "boundary.generic", func(s *schedtest.Scenario) {
		s.Go("", func(*schedtest.Actor) {
			if boundary.Generic() != 2 {
				panic("model ran the declared hook")
			}
		})
	})
}

// written is set by a test before it runs a scenario.
var written int

// TestTestWritesGlobal checks that the model rejects a global that code
// outside package initialization writes, since the model would read the
// initial value instead.
func TestTestWritesGlobal(t *testing.T) {
	written = 5
	_, err := schedtest.Compile(func(s *schedtest.Scenario) {
		s.Go("", func(*schedtest.Actor) {
			if written != 5 {
				panic("model read the zero value")
			}
		})
	})
	if err == nil || !strings.Contains(err.Error(), "modeltest.written") {
		t.Fatal(err)
	}
}

// TestTestCallsSetter checks that the model rejects a hook that a test
// replaces through the setter package initialization also calls.
func TestTestCallsSetter(t *testing.T) {
	configure(fastHook)
	_, err := schedtest.Compile(func(s *schedtest.Scenario) {
		s.Go("", func(*schedtest.Actor) {
			if configured() != 2 {
				panic("model ran the declared hook")
			}
		})
	})
	if err == nil || !strings.Contains(err.Error(), "modeltest.configured") {
		t.Fatal(err)
	}
}

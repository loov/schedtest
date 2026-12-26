package chdir

import (
	"loading/xtest"
	"testing"

	"github.com/loov/schedtest"
)

// TestChdir compiles a scenario after leaving the package directory. Under
// -trimpath the runtime reports the file as loading/chdir/chdir_test.go.
func TestChdir(t *testing.T) {
	t.Chdir("..")
	schedtest.ModelConfig{}.Check(t, func(s *schedtest.Scenario) {
		s.Go("step", func(a *schedtest.Actor) { a.Step("once") })
	}, schedtest.Options{})
}

// TestChdirOutside compiles a scenario after leaving the module.
func TestChdirOutside(t *testing.T) {
	t.Chdir(t.TempDir())
	schedtest.ModelConfig{}.Check(t, func(s *schedtest.Scenario) {
		s.Go("step", func(a *schedtest.Actor) { a.Step("once") })
	}, schedtest.Options{})
}

func TestImportedInitializer(t *testing.T) {
	t.Chdir("../xtest")
	m, err := schedtest.CompileCase(false, xtest.CheckClosed)
	if err != nil {
		t.Fatal(err)
	}
	m.Search(t, schedtest.Options{})
}

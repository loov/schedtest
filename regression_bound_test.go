package schedtest_test

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/loov/schedtest"
)

func TestRegressionShadowedNew(t *testing.T) {
	dir := docModule(t)
	const pkg = `package demo
import ("testing"; "github.com/loov/schedtest")
func new(int) *int { return nil }
type plan struct{}
func constructor() plan { return plan{} }
func (plan) Test(t *testing.T, opts schedtest.Options) {
	if opts.PreemptionBound == nil || *opts.PreemptionBound != 0 { t.Fatal("lost bound") }
}
`
	var src bytes.Buffer
	_, err := schedtest.Explore(t, func(s *schedtest.Scenario) {
		s.Go("actor", func(*schedtest.Actor) { panic("fail") })
	}, schedtest.Options{PreemptionBound: new(0)})
	f, ok := errors.AsType[*schedtest.Failure](err)
	if !ok {
		t.Fatal(err)
	}
	if err := f.WriteRegression(&src, "demo", "TestFound", "constructor"); err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string]string{"plan_test.go": pkg, "found_test.go": src.String()} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if out, err := goTest(dir, "."); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
}

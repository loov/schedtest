package example

import (
	"os"
	"testing"

	"github.com/loov/schedtest"
)

func fail(s *schedtest.Scenario) {
	s.Go("worker", func(a *schedtest.Actor) {
		if a.Choose("pick", 2) == 1 {
			a.Fatal("chosen")
		}
	})
}
func shared(s *schedtest.Scenario) {
	var x int
	s.Go("worker", func(a *schedtest.Actor) { x++ })
	s.Invariant(func() bool { return x == 0 })
}
func TestRun(t *testing.T) {
	test := func(t *testing.T) {
		t.Run("case", func(t *testing.T) {
			o := schedtest.Options{Trace: func([]schedtest.Choice) {
				if os.Getenv("FORBID_STEPS") != "" {
					if err := os.WriteFile("stepped", nil, 0600); err != nil {
						t.Fatal(err)
					}
				}
			}}
			if os.Getenv("SHARED") != "" {
				cfg := schedtest.ModelConfig{SharedMemory: true}
				if os.Getenv("ENGINE") == "reference" {
					cfg.Mode = schedtest.ModelReference
				}
				cfg.Check(t, shared, o)
				return
			}
			switch os.Getenv("ENGINE") {
			case "reference":
				schedtest.ModelConfig{Mode: schedtest.ModelReference}.Check(t, fail, o)
			case "compare":
				schedtest.ModelConfig{Mode: schedtest.ModelCompare}.Check(t, fail, o)
			default:
				schedtest.Check(t, fail, o)
			}
		})
	}
	schedtest.Run(t, test)
}

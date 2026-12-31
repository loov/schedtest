package example

import (
	"os"
	"testing"

	st "github.com/loov/schedtest"
)

func fail(s *st.Scenario) {
	s.Go("worker", func(a *st.Actor) {
		if a.Choose("pick", 2) == 1 {
			a.Fatal("chosen")
		}
	})
}
func shared(s *st.Scenario) {
	var x int
	s.Go("worker", func(a *st.Actor) { x++ })
	s.Invariant(func() bool { return x == 0 })
}
func TestRun(t *testing.T) {
	test := func(t *testing.T) {
		t.Run("case", func(t *testing.T) {
			o := st.Options{Trace: func([]st.Choice) {
				if os.Getenv("FORBID_STEPS") != "" {
					if err := os.WriteFile("stepped", nil, 0600); err != nil {
						t.Fatal(err)
					}
				}
			}}
			if os.Getenv("SHARED") != "" {
				cfg := st.ModelConfig{SharedMemory: true}
				if os.Getenv("ENGINE") == "reference" {
					cfg.Mode = st.ModelReference
				}
				cfg.Check(t, shared, o)
				return
			}
			switch os.Getenv("ENGINE") {
			case "reference":
				st.ModelConfig{Mode: st.ModelReference}.Check(t, fail, o)
			case "compare":
				st.ModelConfig{Mode: st.ModelCompare}.Check(t, fail, o)
			default:
				st.Check(t, fail, o)
			}
		})
	}
	st.Run(t, test)
}

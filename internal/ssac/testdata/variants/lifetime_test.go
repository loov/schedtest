package variants

import (
	"testing"

	st "github.com/loov/schedtest"
)

// Only the second edit remains in the source cache. The machine for
// the first edit must still be able to take its third choice.
func TestEditedMachineLifetime(t *testing.T) {
	first := overlay("package variants\nfunc count() int {return 3}\n")
	second := overlay("package variants\nfunc count() int {return 1}\n")
	first.MaxInstructions, second.MaxInstructions = 10000, 10000
	st.RunWithVariants(t, []st.ModelConfig{first, second}, func(t *testing.T) {
		m, err := first.Compile(setup)
		if err != nil {
			t.Fatal(err)
		}
		if got := second.Check(t, setup, st.Options{}); !got.Complete || got.Runs != 1 {
			t.Fatal(got)
		}
		if got, err := m.Explore(st.Options{}); err != nil || !got.Complete || got.Runs != 3 {
			t.Fatal(got, err)
		}
		path := []st.Choice{{Label: "actor"}, {Label: "pick", Variant: 2}}
		if _, err := m.Explore(st.Options{Schedule: st.Schedule(path)}); err != nil {
			t.Fatal(err)
		}
	})
}

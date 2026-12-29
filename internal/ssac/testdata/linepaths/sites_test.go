package linepaths

import (
	"testing"

	st "github.com/loov/schedtest"
)

func TestPaths(t *testing.T) {
	st.Run(t, func(t *testing.T) {
		for i, setup := range []func(*st.Scenario){first, second} {
			m, err := st.Compile(setup)
			if err != nil {
				t.Fatal(err)
			}
			_, err = m.Explore(st.Options{})
			if (err != nil) != (i == 1) {
				t.Fatalf("setup %d returned %v", i, err)
			}
		}
	})
}

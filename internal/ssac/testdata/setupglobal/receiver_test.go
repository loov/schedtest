package setupglobal

import (
	"testing"

	st "github.com/loov/schedtest"
)

func TestCasePush(t *testing.T) {
	st.RunTest(t, func(t *testing.T) {
		m, err := st.Compile(Push)
		if err != nil {
			t.Fatal(err)
		}
		got, err := m.Explore(st.Options{Verify: true})
		if err != nil || !got.Complete || got.Steps != 3 || marks != 0 {
			t.Fatal(got, err, marks)
		}
	})
}

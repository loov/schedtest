package setupcallback

import (
	"testing"

	st "github.com/loov/schedtest"
)

func TestCaseCallbacks(t *testing.T) {
	st.RunTest(t, func(t *testing.T) {
		m, err := st.Compile(Distinct)
		if err != nil {
			t.Fatal(err)
		}
		for actor, width := range []int{4, 3} {
			label, n := m.Offer(m.Initial, actor)
			if n != 1 {
				t.Fatal(actor, label, n)
			}
			state := m.Resume(m.Initial, st.Choice{Actor: actor, Label: label})
			if label, n := m.Offer(state, actor); label != "pick" || n != width {
				t.Fatal(actor, label, n)
			}
		}
	})
}

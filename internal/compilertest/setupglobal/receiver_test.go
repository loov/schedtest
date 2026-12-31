package setupglobal

import (
	"testing"

	"github.com/loov/schedtest"
)

func TestCasePush(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		m, err := schedtest.Compile(Push)
		if err != nil {
			t.Fatal(err)
		}
		got, err := m.Explore(schedtest.Options{Verify: true})
		if err != nil || !got.Complete || got.Steps != 3 || marks != 0 {
			t.Fatal(got, err, marks)
		}
	})
}

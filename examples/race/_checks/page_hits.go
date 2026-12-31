package race

import (
	"errors"
	"testing"

	"github.com/loov/schedtest"
)

func checkCompiled(t *testing.T) {
	m := machineSSA()
	m.Check = func(s worldSSA) error {
		if s.Shared.X0 != s.Shared.X1 {
			return schedtest.Violation("lost hit")
		}
		return nil
	}
	schedule := witness(t, m, "")
	witness(t, m, schedule)
}

func witness[S comparable](t *testing.T, m schedtest.Machine[S], schedule string) string {
	t.Helper()
	_, err := m.Explore(schedtest.Options{Schedule: schedule})
	var f *schedtest.Failure
	if !errors.As(err, &f) || !errors.Is(err, schedtest.Violation("lost hit")) {
		t.Fatal(schedule, err)
	}
	path := f.Reproducer()
	want := [...]int{2, 2, 3, 3, 3, 2}
	if len(path) != len(want) {
		t.Fatal("lost hit", path)
	}
	for i, id := range want {
		if path[i].Actor != id || path[i].Variant != 0 {
			t.Fatal("lost hit", path)
		}
	}
	return schedtest.Schedule(path)
}

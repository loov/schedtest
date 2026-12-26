package modeltest

import (
	"testing"

	"github.com/loov/schedtest"
)

func shiftMap[K comparable](m *map[K]uint, k K, n int) {
	(*m)[k] >>= n
}

func TestMapShiftAssignment(t *testing.T) {
	// Instrumented builds split a compound assignment into a read and a
	// write, so a failed shift can leave the entry absent.
	n := -1
	m := map[int]uint{}
	runtimeFailure(func() { m[0] <<= n })
	var none map[int]uint
	want := struct {
		Count int
		Nil   string
	}{len(m), runtimeFailure(func() { none[0] <<= n })}
	schedtest.CheckCase(t, want, func(s *schedtest.Scenario, want struct {
		Count int
		Nil   string
	}) {
		s.Go("shift", func(a *schedtest.Actor) {
			n := -1
			m := map[int]uint{}
			alias := m
			const negative = "runtime error: negative shift amount"
			for _, op := range []func(){
				func() { m[0] <<= n },
				func() { shiftMap(&alias, 1, n) },
			} {
				if got := runtimeFailure(op); got != negative || len(m) != want.Count {
					a.Fatal(got, len(m))
				}
				clear(m)
			}
			var none map[int]uint
			if got := runtimeFailure(func() { none[0] <<= n }); got != want.Nil {
				a.Fatal(got)
			}
			m[1] = 8
			if runtimeFailure(func() { m[1] <<= n }) != negative || m[1] != 8 {
				a.Fatal("lost existing entry")
			}
			if runtimeFailure(func() { m[0] = m[0] << n }) != negative || len(m) != 1 {
				a.Fatal("plain assignment inserted entry")
			}
			shiftMap(&m, 1, 2)
			if m[1] != 2 {
				a.Fatal("wrong shift")
			}
		})
	}, schedtest.Options{})
}

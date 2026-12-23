package modeltest

import (
	"maps"
	"testing"

	"github.com/loov/schedtest"
)

func fillMap[K ~int](m map[K]int) {
	for i := range 1024 {
		m[K(i)] = i
	}
}

func TestIntermediateMapStorage(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		input := make(map[int]int)
		fillMap(input)
		s.Go("map", func(a *schedtest.Actor) {
			alias := input
			for i := range 1024 {
				alias[i] = i + 1
			}
			if input[0] != 1 || len(input) != 1024 {
				panic("stale alias")
			}
			a.Step("publish")
			if input[1023] != 1024 {
				panic("lost write")
			}
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	m.Search(t, schedtest.Options{})
	t.Logf("storage after setup and search = %d bytes", m.StorageBytes())
	if got := m.StorageBytes(); got > 2<<20 {
		t.Fatalf("retained %d bytes for 1024 entries", got)
	}
}

func TestMapEditsAcrossAliases(t *testing.T) {
	schedtest.ModelConfig{Mode: schedtest.ModelCompare}.Check(t, func(s *schedtest.Scenario) {
		m := make(map[int]int)
		s.Go("map", func(a *schedtest.Actor) {
			for i := range 20 {
				m[i] = i
			}
			cloned := maps.Clone(m)
			for k := range m {
				delete(m, k)
			}
			if len(m) != 0 || cloned[19] != 19 {
				panic("clone or range")
			}
			clear(cloned)
			cloned[21] = 1
			a.Step("publish")
			if len(m) != 0 || len(cloned) != 1 || cloned[21] != 1 {
				panic("clear")
			}
		})
	}, schedtest.Options{})
}

func TestCanSeesMapEdits(t *testing.T) {
	schedtest.Check(t, func(s *schedtest.Scenario) {
		m := make(map[int]int)
		s.Go("edit", func(a *schedtest.Actor) {
			alias := m
			for i := range 9 {
				m[i] = i
			}
			if !s.Can(func() bool { delete(alias, 0); return len(m) == 8 }) || len(m) != 9 {
				panic("probe isolation")
			}
			alias[4] = 12
			if !s.Can(func() bool { return m[4] == 12 }) {
				panic("replace")
			}
			delete(m, 7)
			if !s.Can(func() bool { return len(alias) == 8 }) {
				panic("delete")
			}
		})
	}, schedtest.Options{})
}

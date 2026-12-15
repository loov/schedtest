package model_test

import (
	"testing"

	"github.com/loov/schedtest"
	"github.com/loov/schedtest/model"
	"github.com/loov/schedtest/model/testdata/boundary"
)

func constantRead(*boundary.Value) int32 { return 7 }

func TestImportedMethod(t *testing.T) {
	setup := func(s *schedtest.Scenario) {
		var v boundary.Value
		s.Go(func() {
			if v.Add(1) != 1 || v.Read() != 7 {
				panic("unexpected value")
			}
		})
	}
	cfg := model.Config{Compare: true, Replace: map[string]string{"github.com/loov/schedtest/model/testdata/boundary.Value.Read": "constantRead"}}
	m, err := cfg.Compile(setup)
	if err != nil {
		t.Fatal(err)
	}
	m.Search(t, schedtest.Options{})
	m, err = model.Compile(setup)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = m.Explore(schedtest.Options{}); err == nil {
		t.Fatal("replacement leaked into next compilation")
	}
}

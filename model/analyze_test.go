package model_test

import (
	"strconv"
	"strings"
	"testing"

	"github.com/loov/schedtest"
	"github.com/loov/schedtest/model"
)

func externalCode() string { return strconv.Itoa(42) }
func fixedCode(n int) string {
	if n != 42 {
		panic("unexpected input")
	}
	return "fixed"
}

func TestPreflight(t *testing.T) {
	_, err := model.Compile(func(s *schedtest.Scenario) {
		s.Go("bad", func(a *schedtest.Actor) {
			if a.Index() > 0 {
				_ = externalCode()
			}
			ch := make(chan int)
			<-ch
		})
	})
	if err == nil {
		t.Fatal("missing errors")
	}
	for _, want := range []string{"analyze_test.go:", "externalCode", "strconv.Itoa", "make chan", "<-", "→"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("missing %q: %v", want, err)
		}
	}
}

func TestReplacement(t *testing.T) {
	setup := func(s *schedtest.Scenario) {
		s.Go("read", func() {
			if externalCode() != "fixed" {
				panic("unexpected result")
			}
		})
	}
	cfg := model.Config{Compare: true, Replace: map[string]string{"strconv.Itoa": "fixedCode"}}
	m, err := cfg.Compile(setup)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Explore(schedtest.Options{}); err != nil {
		t.Fatal(err)
	}
	if _, err := model.Compile(setup); err == nil {
		t.Fatal("state leaked across compilations")
	}
	cfg.Replace["strconv.Itoa"] = "externalCode"
	if _, err := cfg.Compile(setup); err == nil || !strings.Contains(err.Error(), "signature") {
		t.Fatal(err)
	}
}

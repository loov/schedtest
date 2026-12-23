package gosource

import (
	"io"
	"testing"
)

func TestRegressionRepeatedType(t *testing.T) {
	r := Regression{Package: "p", Test: "TestReplay", Target: "spec", Body: "spec(t,Call{})"}
	allocs := func(n int) float64 {
		r.Names = make([]string, n)
		for i := range r.Names {
			r.Names[i] = "Call"
		}
		return testing.AllocsPerRun(3, func() {
			if err := r.WriteBody(io.Discard); err != nil {
				t.Fatal(err)
			}
		})
	}
	one, many := allocs(1), allocs(100)
	if many > 2*one {
		t.Fatalf("%.0f allocations for one reference, %.0f for 100", one, many)
	}
	r.Names = append(r.Names, "t")
	if err := r.WriteBody(io.Discard); err == nil {
		t.Fatal("missed a shadowed name")
	}
}

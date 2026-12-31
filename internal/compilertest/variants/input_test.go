package variants

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/loov/schedtest"
)

func TestLayout(t *testing.T) {
	src, err := os.ReadFile("input.go")
	if err != nil {
		t.Fatal(err)
	}
	var configs []schedtest.ModelConfig
	for _, fields := range []string{"A, B [1]int", "B, A [1]int", "A, B [2]int", "A, B [1]int8", "A, B [1]int `json:\"value\"`"} {
		data := bytes.Replace(src, []byte("A, B [1]int"), []byte(fields), 1)
		data = bytes.Replace(data, []byte("x.A[0]"), []byte("int(x.A[0])+1"), 1)
		data = bytes.Replace(data, []byte("x.B[0]"), []byte("int(x.B[0])+1"), 1)
		if len(configs) > 0 {
			data = bytes.Replace(data, []byte("option[int]"), []byte("option[uint]"), 1)
		}
		configs = append(configs, schedtest.ModelConfig{Overlay: map[string][]byte{"input.go": data}})
	}
	schedtest.RunWithVariants(t, configs, func(t *testing.T) {
		var x pair
		x.A[0], x.B[0] = 2, 4
		for i, cfg := range configs {
			a, errA := cfg.CompileCase(x, row)
			b, errB := cfg.CompileCase(&x, address)
			c, errC := cfg.CompileCase(selected{Count: 3}, generic)
			if i == 0 {
				if errA != nil || errB != nil || errC != nil {
					t.Fatal(errA, errB, errC)
				}
				if got := c.Search(t, schedtest.Options{}); got.Runs != 3 {
					t.Fatal(got)
				}
				if got := a.Search(t, schedtest.Options{}); got.Runs != 3 {
					t.Fatal(got)
				}
				if got := b.Search(t, schedtest.Options{}); got.Runs != 5 {
					t.Fatal(got)
				}
				// Only the overlay adds a third choice. The subtest must
				// keep the selected configuration when it calls CheckCase.
				path := []schedtest.Choice{{Label: "row"}, {Label: "pick", Variant: 2}}
				cfg.CheckCases(t, []pair{x}, func(pair) string { return "overlay" }, row,
					schedtest.Options{Schedule: schedtest.Schedule(path)})
				continue
			}
			for _, err := range []error{errA, errB, errC} {
				if err == nil || !strings.Contains(err.Error(), "case input") {
					t.Fatalf("row %d: %v", i, err)
				}
			}
		}
	})
}

// A package-local Point and image.Point have identical layouts.
// Changing the package matters even for an unused type argument.
func TestNestedLayout(t *testing.T) {
	src, err := os.ReadFile("nested.go")
	if err != nil {
		t.Fatal(err)
	}
	var configs []schedtest.ModelConfig
	for _, edit := range [][2]string{
		{"[1]foreign", "[1]image.Point"},
		{"[1]foreign", "[1]Point"},
		{"option[Point]", "option[foreign]"},
		{"X, Y int", "Y, X int"},
		{"X, Y int", "X, Y int `json:\"coord\"`"},
	} {
		data := strings.Replace(string(src), edit[0], edit[1], 1)
		if data == string(src) {
			t.Fatalf("no edit for %q", edit[0])
		}
		data = strings.ReplaceAll(data, "x.Choice.Count", "x.Choice.Count+1")
		configs = append(configs, schedtest.ModelConfig{Overlay: map[string][]byte{"nested.go": []byte(data)}})
	}
	schedtest.RunWithVariants(t, configs, func(t *testing.T) {
		var x nested
		x.Coords[0].X, x.Local.Y, x.Choice.Count = 1, 2, 3
		step := func(n, x int) (int, int) { return n, x }
		for i, cfg := range configs {
			a, errA := cfg.CompileCase(x, nestedValue)
			b, errB := cfg.CompileLinearCase(0, step, x, nestedLinear)
			if i == 0 {
				if errA != nil || errB != nil {
					t.Fatal(errA, errB)
				}
				for _, m := range []schedtest.Compiled{a, b} {
					if got := m.Search(t, schedtest.Options{}); !got.Complete || got.Runs != 7 {
						t.Fatal(got)
					}
				}
				continue
			}
			for _, err := range []error{errA, errB} {
				if err == nil || !strings.Contains(err.Error(), "case input") {
					t.Errorf("edit %d: %v", i, err)
				}
			}
		}
	})
}

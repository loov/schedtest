package schedtest

import (
	"testing"

	"golang.org/x/tools/go/ssa"
)

func TestBlockKeyScope(t *testing.T) {
	runGoTests(t, "internal/ssac/testdata/blockkey", "TestBlockKey")
}

// Discovering block shapes must still catch layouts that cannot run,
// even though only the child allocates registers and binds operations.
func TestFrameShapeValidation(t *testing.T) {
	for _, tc := range []struct {
		expr    string
		limited bool
	}{
		{"new([8]int)[*p]", false},
		{"new([2097152]int)[*p]", true},
		{"new(struct{ X [2097152]int }).X[*p]", true},
	} {
		t.Run(tc.expr, func(t *testing.T) {
			fn := layoutPackage(t, tc.expr).Func("run")
			a := analysis{functions: []*ssa.Function{fn}}
			defer func() {
				r := recover()
				if _, ok := r.(limitation); !ok && r != nil {
					panic(r)
				}
				if (r != nil) != tc.limited {
					t.Fatalf("got %v, want limitation=%t", r, tc.limited)
				}
			}()
			if _, err := (frameShapes{}).collect(a); err != nil {
				t.Fatal(err)
			}
		})
	}
}

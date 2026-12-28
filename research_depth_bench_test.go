package schedtest

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/loov/schedtest/internal/gosource"
	"golang.org/x/tools/go/ssa"
)

func depthPackage(t testing.TB, src []byte) *ssa.Package {
	t.Helper()
	meta, err := gosource.List("internal/ssac/testdata/structcase")
	if err != nil {
		t.Fatal(err)
	}
	files, err := meta.Files("recursive.go", false)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(meta.Dir, "depth_bench_test.go")
	pkg, err := loadOverlay(meta, append(files, path), map[string][]byte{path: src})
	if err != nil {
		t.Fatal(err)
	}
	if pkg.Func("twiceRec") == nil {
		t.Fatal("missing recursive helper")
	}
	return pkg
}

// Give the same helper a literal initial depth at each call site.
func depthFixtures(t testing.TB, depths ...int) *ssa.Package {
	t.Helper()
	src := []byte(`package structcase

import st "github.com/loov/schedtest"
`)
	for _, depth := range depths {
		src = fmt.Appendf(src, `
func Depth%[1]d(s *st.Scenario) {
	s.Go("tree", func(a *st.Actor) {
		if twiceRec(a, %[1]d) != 1 << %[1]d {
			a.Fatal("wrong tree")
		}
	})
}
`, depth)
	}
	return depthPackage(t, src)
}

// Each invocation charges 25 SSA instructions, including debug references.
// The 2,047 calls at depth ten fit the 65,536 budget. The 4,095 at eleven
// exceed it even when the emitted Go contains just one body.
func TestStudyFrameDepth(t *testing.T) {
	pkg := depthFixtures(t, 10, 11)
	target := pkg.Func("twiceRec")
	fn := pkg.Func("Depth10")
	code, err := boundaryMachine(fn, target, nil)
	if err != nil {
		t.Fatal(err)
	}
	// Visit the entry and every leaf with both earlier runners disabled.
	checkStudyAllocs(t, "structcase", code, len(fn.Params), 1+(1<<10))

	for _, frame := range []*ssa.Function{nil, target} {
		if _, err := boundaryMachine(pkg.Func("Depth11"), frame, nil); err == nil || !strings.Contains(err.Error(), "helper expansion exceeds budget") {
			t.Fatalf("explicit=%t: want expansion budget error, got %v", frame != nil, err)
		}
	}
}

// Measure layout analysis and Go emission starting from the same
// analyzed scenario. Exclude loading SSA and building the Go binary.
func BenchmarkFrameDepth(b *testing.B) {
	depths := []int{1, 3, 6, 8, 9, 10}
	pkg := depthFixtures(b, depths...)
	for _, depth := range depths {
		fn := pkg.Func(fmt.Sprintf("Depth%d", depth))
		a, err := analyze(fn, ModelConfig{})
		if err != nil {
			b.Fatal(err)
		}
		for _, mode := range []struct {
			name  string
			frame *ssa.Function
		}{{"inline", nil}, {"explicit", pkg.Func("twiceRec")}} {
			b.Run(fmt.Sprintf("depth=%d/%s", depth, mode.name), func(b *testing.B) {
				b.ReportAllocs()
				var size int
				for b.Loop() {
					src, err := emitFixedCalls(fn, &a, mode.frame)
					if err != nil {
						b.Fatal(err)
					}
					size = len(src)
				}
				b.ReportMetric(float64(size), "B/source")
			})
		}
	}
}

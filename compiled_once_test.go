package schedtest

import (
	"strings"
	"testing"
)

func TestCompiledOnce(t *testing.T) {
	const dir = "internal/ssac/testdata/caseinput"
	pkg := loadTestPackage(t, dir)
	for _, name := range []string{"OnceStep", "OnceAtomic"} {
		t.Run(name, func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func(name), 19, 30, 12, 26) })
	}
	for _, name := range []string{"oncePanic", "onceFault", "onceNil", "onceDefer", "onceNested", "onceRebind"} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileFixedSetup(pkg.Func(name)); err == nil || !strings.Contains(err.Error(), "once.go:") {
				t.Fatalf("missing source diagnostic for %s: %v", name, err)
			}
		})
	}
}

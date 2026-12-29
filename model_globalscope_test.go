package schedtest

import (
	"go/token"
	"path/filepath"
	"slices"
	"testing"

	"github.com/loov/schedtest/internal/gosource"
	"golang.org/x/tools/go/ssa"
)

// The lists can overlap. A test may call a helper that initialization
// also reaches indirectly. Keep the order and multiplicity of each scan.
func TestGlobalUsers(t *testing.T) {
	g, h := new(ssa.Global), new(ssa.Global)
	body := func(code ...ssa.Instruction) *ssa.Function {
		return &ssa.Function{Blocks: []*ssa.BasicBlock{{Instrs: code}}}
	}
	read := &ssa.UnOp{Op: token.MUL, X: g}
	write := &ssa.Store{Addr: g, Val: h}
	reader, writer := body(read), body(read, write)
	other := body(&ssa.UnOp{Op: token.MUL, X: h})
	call := body(&ssa.Call{Call: ssa.CallCommon{Value: writer}})
	s := initScope{
		init:     []*ssa.Function{other, writer},
		indirect: []*ssa.Function{reader, writer},
		tests:    []*ssa.Function{other, writer, reader},
		other:    []*ssa.Function{other, reader, call},
	}
	s.indexUses()
	if !slices.Equal(s.initUsers[g], []*ssa.Function{writer}) ||
		!slices.Equal(s.preRunUsers[g], []*ssa.Function{reader, writer, writer, reader}) ||
		!slices.Equal(s.otherUsers[g], []*ssa.Function{reader}) ||
		!slices.Equal(s.initUsers[h], []*ssa.Function{other, writer}) ||
		!slices.Equal(s.uses[g][writer], []ssa.Instruction{read, write}) {
		t.Fatal("global uses changed order or repeated instructions")
	}
	var a analysis
	if a.changedBy(initializer{global: g}, &s) != writer {
		t.Error("missed write before setup")
	}
	if !a.writtenOutsideInit(&s, g, ModelConfig{}) {
		t.Error("missed a caller that never names the global")
	}
	s.other = s.other[:2]
	if a.writtenOutsideInit(&s, g, ModelConfig{}) {
		t.Error("read counted as a write")
	}
}

func TestGlobalWriterOrder(t *testing.T) {
	meta, err := gosource.List("internal/modeltest")
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(meta.Dir, "writers_test.go")
	const src = `package modeltest
var g int
func TestFirst(){ first() }
func TestSecond(){ second() }
func first(){g++}
func second(){g++}
`
	pkg, err := loadOverlay(meta, []string{file}, map[string][]byte{file: []byte(src)})
	if err != nil {
		t.Fatal(err)
	}
	for _, tests := range [][]*ssa.Function{{pkg.Func("TestFirst"), pkg.Func("TestSecond")}, {pkg.Func("TestSecond"), pkg.Func("TestFirst")}} {
		s := &initScope{other: tests}
		s.tests = s.testCode()
		s.indexUses()
		var a analysis
		if got := a.changedBy(initializer{global: pkg.Var("g")}, s); got != pkg.Func("first") {
			t.Errorf("writer %v", got)
		}
	}
}

package schedtest

import (
	"go/token"
	"slices"
	"testing"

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

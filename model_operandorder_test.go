package schedtest

import (
	"testing"

	"golang.org/x/tools/go/ssa"
)

func TestOperandReferences(t *testing.T) {
	for _, tc := range []struct {
		firstAddr, lastAddr, value bool
	}{
		{true, true, false},
		{true, false, true},
		{false, true, true},
		{false, false, true},
	} {
		x, y := new(ssa.Parameter), new(ssa.Parameter)
		first := &ssa.DebugRef{X: x, IsAddr: tc.firstAddr}
		other := &ssa.DebugRef{X: y, IsAddr: true}
		last := &ssa.DebugRef{X: x, IsAddr: tc.lastAddr}
		end := &ssa.BasicBlock{Index: 1, Instrs: []ssa.Instruction{last}}
		start := &ssa.BasicBlock{Instrs: []ssa.Instruction{first, other}, Succs: []*ssa.BasicBlock{end}}
		o := operandOrderer{fn: &ssa.Function{Blocks: []*ssa.BasicBlock{start, end}}}
		o.instructions()
		if o.refs[x] != (operandRefs{first, tc.value}) || o.refs[y] != (operandRefs{other, false}) {
			t.Fatalf("%+v: got x %+v, y %+v", tc, o.refs[x], o.refs[y])
		}
	}
}

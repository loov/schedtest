package schedtest

import (
	"go/token"
	"testing"

	"golang.org/x/tools/go/ssa"
)

func TestLivenessBudget(t *testing.T) {
	// 24,000 slots at 24,000 program points need more than 64 MiB
	// even before accounting for the slice headers.
	const n = 24000
	f := functionLayout{
		fn:    &ssa.Function{Prog: ssa.NewProgram(token.NewFileSet(), 0)},
		slots: make(map[ssa.Value]int, n),
		code:  make([]ssa.Instruction, n),
	}
	for i := range n {
		f.slots[new(ssa.Parameter)] = i
	}
	defer func() {
		if v := recover(); v == nil {
			t.Error("accepted oversized liveness table")
		} else if _, ok := v.(limitation); !ok {
			panic(v)
		}
		if f.live != nil {
			t.Error("allocated table before checking size")
		}
	}()
	f.liveness()
}

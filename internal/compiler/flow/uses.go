package flow

import "golang.org/x/tools/go/ssa"

// Uses lists the instructions that consume x, ignoring source-level debug
// references.
func Uses(x ssa.Value) []ssa.Instruction {
	var out []ssa.Instruction
	for _, ref := range *x.Referrers() {
		if _, debug := ref.(*ssa.DebugRef); !debug {
			out = append(out, ref)
		}
	}
	return out
}

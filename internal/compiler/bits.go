package compiler

import (
	"go/types"

	"golang.org/x/tools/go/ssa"
)

// BitCall reports whether a math/bits call cannot park or panic. Division
// and remainder need the model's zero and overflow checks before the call.
func BitCall(c *ssa.Call) bool {
	fn, ok := c.Call.Value.(*ssa.Function)
	if !ok || fn.Pkg == nil || fn.Pkg.Pkg.Path() != "math/bits" ||
		fn.Object() == nil || fn.Object().Parent() != fn.Pkg.Pkg.Scope() {
		return false
	}
	switch fn.Name() {
	case "Len", "Len8", "Len16", "Len32", "Len64",
		"OnesCount", "OnesCount8", "OnesCount16", "OnesCount32", "OnesCount64",
		"LeadingZeros", "LeadingZeros8", "LeadingZeros16", "LeadingZeros32", "LeadingZeros64",
		"TrailingZeros", "TrailingZeros8", "TrailingZeros16", "TrailingZeros32", "TrailingZeros64",
		"Reverse", "Reverse8", "Reverse16", "Reverse32", "Reverse64",
		"ReverseBytes", "ReverseBytes16", "ReverseBytes32", "ReverseBytes64",
		"RotateLeft", "RotateLeft8", "RotateLeft16", "RotateLeft32", "RotateLeft64",
		"Add", "Add32", "Add64", "Sub", "Sub32", "Sub64", "Mul", "Mul32", "Mul64":
		return true
	}
	return false
}

// Both results have the same unsigned type. Keep them together until
// the SSA extracts split them into independently live registers.
func bitPair(v ssa.Value) bool {
	c, ok := v.(*ssa.Call)
	if !ok {
		return false
	}
	t, ok := c.Type().(*types.Tuple)
	return ok && t.Len() == 2 && BitCall(c)
}

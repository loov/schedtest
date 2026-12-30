package compiler

import "golang.org/x/tools/go/ssa"

// CallControl replaces an analyzed direct call. An empty Reject yields
// once. Otherwise the name identifies the violation if execution reaches
// the call. Arguments have already been evaluated at this instruction.
type CallControl struct {
	Call   *ssa.Call
	Reject string
}

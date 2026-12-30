package compiler

import (
	"golang.org/x/tools/go/ssa"
)

// Global gives a package variable's proven initial value. A nil
// Value means that the model starts the variable at zero.
type Global struct {
	Addr  *ssa.Global
	Value *ssa.Const
}

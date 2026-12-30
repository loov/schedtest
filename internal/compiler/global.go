package compiler

import (
	"go/types"

	"golang.org/x/tools/go/ssa"
)

// Global gives a package variable's proven initial value. A nil
// Value means that the model starts the variable at zero.
type Global struct {
	Addr  *ssa.Global
	Value *ssa.Const
}

// Install the cells before setup. A helper may read through an alias
// before the first assignment, or a case may skip that assignment.
// Never read the current value in the host package.
func (s *setup) initGlobals(globals []Global) {
	for _, init := range globals {
		g := init.Addr
		t := g.Type().(*types.Pointer).Elem()
		if g.Pkg != s.root.Pkg || !scalar(t) {
			continue
		}
		if len(s.types) >= 1024 {
			fail(s.root, nil, "setup exceeds fixed layout budget")
		}
		id := len(s.types)
		s.fields[g] = id
		s.types = append(s.types, t)
		s.words++
		if init.Value != nil {
			s.initialize(setupView{field: id}, init.Value)
		}
	}
}

// Global operands bypass closure bindings in SSA. Actors and checks
// start after setup, so include stores after their registration too.
// Lane packing will remap these slots along with ordinary captures.
func (s *setup) bindGlobals() {
	for v, id := range s.fields {
		g, ok := v.(*ssa.Global)
		if !ok {
			continue
		}
		s.charge(nil, len(s.groups)+len(s.checks))
		for _, b := range s.groups {
			b.captures[g] = id
		}
		for _, b := range s.checks {
			b.captures[g] = id
		}
	}
}

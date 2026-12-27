package ssac

import (
	"go/types"

	"golang.org/x/tools/go/ssa"
)

// Only a direct store on the specialized setup path can establish the
// initial value. Earlier loads and stores in case-dependent branches
// must already have a slot. Never read the host package's variable.
func (s *setup) initGlobal(at *ssa.Store, g *ssa.Global) {
	if _, ok := s.fields[g]; ok {
		return
	}
	t := g.Type().(*types.Pointer).Elem()
	if g.Pkg != s.root.Pkg || !scalar(t) {
		fail(s.root, at, "need a package-local scalar global")
	}
	s.fields[g] = len(s.types)
	s.types = append(s.types, t)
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

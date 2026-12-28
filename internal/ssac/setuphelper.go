package ssac

import (
	"go/types"
	"slices"

	"golang.org/x/tools/go/ssa"
)

// Constructors can return a known pointer into the setup layout. Only
// a direct local call can bind an immutable capture to its result.
func (s *setup) constructor(call *ssa.Call) bool {
	fn, ok := call.Call.Value.(*ssa.Function)
	if !ok || fn.Signature.Recv() != nil || fn.Parent() != nil || fn.Signature.Results().Len() != 1 {
		return false
	}
	if origin := fn.Origin(); origin != nil {
		fn = origin
	}
	ptr, ok := types.Unalias(call.Type()).(*types.Pointer)
	if !ok || fn.Pkg != s.root.Pkg {
		return false
	}
	_, ok = ptr.Elem().Underlying().(*types.Struct)
	return ok
}

// An allocation for a captured pointer precedes the call that initializes
// it. Check the cell's uses now, then resolve the call in the current
// loop iteration when a closure captures the cell or setup loads it.
func (s *setup) constructorCell(cell *ssa.Alloc) {
	for _, use := range *cell.Referrers() {
		store, ok := use.(*ssa.Store)
		if !ok || store.Addr != cell {
			continue
		}
		call, called := store.Val.(*ssa.Call)
		_, boxed := store.Val.(*ssa.MakeInterface)
		if called && (s.constructor(call) || readLocker(call)) || boxed && syncType(store.Val.Type(), "Locker") {
			if s.boundCells == nil {
				s.boundCells = map[ssa.Value]ssa.Value{}
			}
			s.bindValue(store.Val, store.Val)
			return
		}
	}
}

func (s *setup) binding(at ssa.Instruction, v ssa.Value) ssa.Value {
	target := s.boundCells[v]
	switch target.(type) {
	case *ssa.Call, *ssa.MakeInterface:
		return s.value(at, target)
	}
	return target
}

// Expand setup functions that receive the scenario or construct a record.
// Check the original call target, even if specialization has resolved
// a function value. Only a direct call can enter a setup helper.
func (s *setup) setupHelper(at *ssa.Call, args []ssa.Value) bool {
	fn, ok := at.Call.Value.(*ssa.Function)
	scenario := len(args) > 0 && args[0] == s.root.Params[0]
	constructor := s.constructor(at)
	if !ok || !scenario && !constructor || fn.Signature.Recv() != nil {
		return false
	}
	decl := fn
	if origin := fn.Origin(); origin != nil {
		decl = origin
	}
	if decl.Pkg != s.root.Pkg || decl.Parent() != nil {
		return false
	}
	if len(fn.Blocks) == 0 || len(fn.FreeVars) != 0 || len(fn.Params) != len(args) ||
		!constructor && fn.Signature.Results().Len() != 0 || fn.Signature.Variadic() || s.intrinsic == nil || s.intrinsic(fn) {
		fail(s.root, at, "need a direct setup helper returning at most a record pointer")
	}
	if fn == s.root || slices.Contains(s.helpers, fn) || len(s.helpers) == 32 {
		fail(s.root, at, "recursive or deep setup helper call")
	}

	// Each call binds the same SSA parameters and capture cells to a
	// fresh set of arguments. Only the resulting storage and registrations
	// survive the return to the caller.
	values, cells := s.values, s.boundCells
	s.values = map[ssa.Value]ssa.Value{}
	s.boundCells = map[ssa.Value]ssa.Value{}
	for i, arg := range args {
		p := fn.Params[i]
		s.values[p] = arg
		if scenario && i == 0 || scalar(p.Type()) {
			continue
		}
		if _, ok := p.Type().(*types.Chan); ok && s.setupChannel(arg) != nil {
			continue
		}
		if _, ok := arg.(*setupLocker); ok && syncType(p.Type(), "Locker") {
			s.bindValue(p, arg)
			continue
		}
		if f, ok := arg.(*ssa.Function); ok {
			if condThunk(f) {
				s.bindValue(p, f)
				continue
			}
			decl := f
			if origin := f.Origin(); origin != nil {
				decl = origin
			}
			if decl.Pkg != s.root.Pkg || decl.Synthetic != "" || len(f.FreeVars) != 0 ||
				len(f.Blocks) == 0 || f.Signature.Recv() != nil || f.Signature.Variadic() || s.intrinsic(f) {
				fail(s.root, at, "need a closed local callback")
			}
			s.bindValue(p, f)
			continue
		}
		if c, ok := arg.(*ssa.MakeClosure); ok && (s.boundProbe(c) || s.capturedCallback(c)) {
			s.bindValue(p, c)
			continue
		}
		_, slot := s.fields[arg]
		if _, ptr := types.Unalias(p.Type()).(*types.Pointer); !ptr || !slot && s.records[arg] == nil {
			fail(s.root, at, "need scalar or known storage for setup helper argument")
		}
		s.bindValue(p, arg)
	}
	s.helpers = append(s.helpers, fn)
	result := s.run(fn)
	s.helpers = s.helpers[:len(s.helpers)-1]
	s.values, s.boundCells = values, cells
	if constructor {
		s.values[at] = result
	}
	return true
}

// A setup callback can outlive its registration. Only bind addresses
// that the actor can still read and write in the machine snapshot.
func (s *setup) capturedCallback(c *ssa.MakeClosure) bool {
	fn, ok := c.Fn.(*ssa.Function)
	if !ok || fn.Parent() == nil || fn.Pkg != s.root.Pkg || fn.Synthetic != "" ||
		len(fn.Blocks) == 0 || fn.Signature.Recv() != nil || fn.Signature.Variadic() ||
		len(fn.FreeVars) != len(c.Bindings) || s.intrinsic(fn) {
		return false
	}
	for _, v := range c.Bindings {
		id, ok := s.fields[v]
		if !ok || !(scalar(s.types[id]) || atomicScalar(s.types[id]) != nil || s.channels[id] != nil) {
			return false
		}
	}
	return true
}

// Accept only a wrapper that calls the captured lock's try method
// and returns its result. An ordinary closure can do other work even
// if its signature matches and it captures the very same lock.
func (s *setup) boundProbe(c *ssa.MakeClosure) bool {
	fn, ok := c.Fn.(*ssa.Function)
	if !ok || fn.Synthetic == "" || len(fn.Params) != 0 || len(fn.FreeVars) != 1 ||
		len(c.Bindings) != 1 || len(fn.Blocks) != 1 || len(fn.Blocks[0].Instrs) != 2 {
		return false
	}
	id, known := s.fields[c.Bindings[0]]
	if !known || !s.mutexes[id] {
		return false
	}
	ins := fn.Blocks[0].Instrs
	call, ok := ins[0].(*ssa.Call)
	ret, returns := ins[1].(*ssa.Return)
	if !ok || !returns || len(ret.Results) != 1 || ret.Results[0] != call || len(call.Call.Args) != 1 {
		return false
	}
	recv := fn.FreeVars[0]
	return (method(call, recv, "TryLock") || method(call, recv, "TryRLock")) &&
		fn.Object() == call.Call.StaticCallee().Object()
}

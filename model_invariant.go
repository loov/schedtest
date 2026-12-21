package schedtest

import (
	"go/types"
	"iter"

	"github.com/loov/schedtest/internal/contract"
	"golang.org/x/tools/go/ssa"
)

// typeCheck is one value whose type has invariants. The value lives in
// memory that setup allocated, so its address never moves.
type typeCheck struct {
	addr    int64
	fn      int64   // function ID of the type's invariant method
	mutexes []int64 // addresses of the mutexes inside the value
}

// typeInvariants finds the invariant methods that the contract rewrite
// added to the types of local packages. A type that embeds one of them has
// the method too, but the invariant is about the embedded value, whose
// mutexes say when it is at rest.
func typeInvariants(prog *ssa.Program) map[types.Type]*ssa.Function {
	found := map[types.Type]*ssa.Function{}
	for _, pkg := range prog.AllPackages() {
		for _, member := range pkg.Members {
			t, ok := member.(*ssa.Type)
			if !ok {
				continue
			}
			// Method sets are slow to build, so look for the declared
			// method first. That also leaves out promoted ones.
			named, ok := types.Unalias(t.Type()).(*types.Named)
			if !ok {
				continue
			}
			for m := range named.Methods() {
				if m.Name() == contract.InvariantMethod {
					sel := types.NewMethodSet(types.NewPointer(named)).Lookup(m.Pkg(), contract.InvariantMethod)
					found[named] = prog.MethodValue(sel)
				}
			}
		}
	}
	return found
}

// findTypeChecks lists the values with invariants in the memory that setup
// allocated, including values nested in the fields and elements of other
// values. Values that actors allocate later are not checked. Setup memory is
// never collected, so the list also has objects that setup dropped. Leaving
// them out would take a trace of every root, and a missed root would drop
// a check without notice.
func (s *image) findTypeChecks(invariants map[types.Type]*ssa.Function) []typeCheck {
	if len(invariants) == 0 {
		return nil
	}
	var checks []typeCheck
	var walk func(addr int64, t types.Type)
	walk = func(addr int64, t types.Type) {
		if fn := invariants[types.Unalias(t)]; fn != nil {
			c := typeCheck{addr: addr, fn: s.function(fn).id}
			mutexes(addr, t, &c.mutexes)
			checks = append(checks, c)
		}
		for off, part := range parts(t) {
			walk(addr+off, part)
		}
	}
	for _, obj := range s.objects[:s.fixed] {
		if obj.elem == nil {
			continue
		}
		size := width(obj.elem)
		for addr := obj.base; addr+size <= obj.base+obj.size; addr += size {
			walk(addr, obj.elem)
		}
	}
	return checks
}

// mutexes appends the addresses of the sync.Mutex and sync.RWMutex
// values stored inside a value of type t at addr.
func mutexes(addr int64, t types.Type, out *[]int64) {
	switch special(t) {
	case "sync.Mutex", "sync.RWMutex":
		*out = append(*out, addr)
		return
	}
	for off, part := range parts(t) {
		mutexes(addr+off, part, out)
	}
}

// parts yields the fields of a struct or the elements of an array with
// their offsets in words. A type that the model keeps in one word, such as
// sync.Once, has no parts, whatever its Go struct holds.
func parts(t types.Type) iter.Seq2[int64, types.Type] {
	return func(yield func(int64, types.Type) bool) {
		if _, ok := specialKind(t); ok {
			return
		}
		switch u := t.Underlying().(type) {
		case *types.Struct:
			var off int64
			for f := range u.Fields() {
				if !yield(off, f.Type()) {
					return
				}
				off += width(f.Type())
			}
		case *types.Array:
			size := width(u.Elem())
			for i := range u.Len() {
				if !yield(i*size, u.Elem()) {
					return
				}
			}
		}
	}
}

// atRest reports whether no actor holds a mutex inside the value, so its
// invariants must hold. A step that locks one of them changes the answer,
// so the reads count as accesses of the current step.
func (s *image) atRest(c typeCheck) bool {
	for _, mu := range c.mutexes {
		s.trackRead(mu)
		if s.load(mu) != 0 {
			return false
		}
	}
	return true
}

package ssac

import (
	"fmt"
	"go/token"
	"go/types"

	"golang.org/x/tools/go/ssa"
)

// An input expression survives setup specialization. It can supply
// initial data and select scalar setup paths within a fixed layout.
type caseValue struct {
	ssa.Value
	typ  types.Type
	expr string
}

func (v *caseValue) Type() types.Type { return v.typ }

func (v *caseValue) field(i int) *caseValue {
	f := v.typ.Underlying().(*types.Struct).Field(i)
	return &caseValue{v.Value, f.Type(), v.expr + "." + f.Name()}
}

func (v *caseValue) element(i int) *caseValue {
	return &caseValue{v.Value, v.typ.Underlying().(*types.Array).Elem(), fmt.Sprintf("%s[%d]", v.expr, i)}
}

// These library fields have a known all-zero representation in the
// model. Importing their internal fields or copying a lock into the
// snapshot would expose the host implementation.
func zeroCaseField(t types.Type) bool {
	return isMutex(t) || isRWMutex(t) || isWaitGroup(t) || atomicScalar(t) != nil || isOnce(t) || opaqueCaseField(t)
}

// The input may contain a field the scenario never touches. Require a
// zero value even for these fields, and refuse any access during lowering.
func opaqueCaseField(t types.Type) bool {
	n, ok := types.Unalias(t).(*types.Named)
	if !ok {
		return false
	}
	pkg := n.Obj().Pkg()
	return pkg != nil && pkg.Path() == "time" && pkg.Scope().Lookup("Time") == n.Obj()
}

// Only name types that the generated package-level declaration can
// refer to. Reject unsupported inputs even if the setup ignores them.
func (s *setup) bindCase(param *ssa.Parameter) {
	t := types.Unalias(param.Type())
	ptr, indirect := t.(*types.Pointer)
	if indirect {
		t = types.Unalias(ptr.Elem())
	}
	// A package-level named input needs no imports for its fields.
	_, named := t.(*types.Named)
	var check func(types.Type)
	check = func(t types.Type) {
		s.charge(nil, 1)
		switch x := t.(type) {
		case *types.Named:
			obj := x.Obj()
			if _, ok := x.Underlying().(*types.Struct); !ok || obj.Parent() != s.root.Pkg.Pkg.Scope() ||
				x.TypeArgs().Len() != 0 || s.allowStruct == nil || !s.allowStruct(x) {
				fail(s.root, nil, "need a package-local case struct without contracts")
			}
			check(x.Underlying())
			return
		case *types.Struct:
			for field := range x.Fields() {
				if field.Name() == "_" || field.Embedded() {
					fail(s.root, nil, "need explicit case fields")
				}
				if indirect && named && zeroCaseField(field.Type()) {
					s.charge(nil, 1)
					continue
				}
				check(field.Type())
			}
			return
		case *types.Array:
			if scalarArray(x) {
				return
			}
		case *types.Basic:
			if scalar(x) {
				return
			}
		}
		fail(s.root, nil, "unsupported case input "+t.String())
	}
	check(t)
	arg := t
	if indirect {
		arg = types.NewPointer(t)
	}
	s.parameter = types.TypeString(arg, func(*types.Package) string { return "" })
	if !indirect {
		s.values[param] = &caseValue{param, t, "inputSSA"}
		return
	}
	// Copy the pointee into one set of world slots. Captured copies
	// of the pointer refer to these slots, never to the caller's data.
	s.values[param] = param
	r := s.record(nil, t)
	if r.fields != nil {
		s.records[param] = r
	} else {
		s.fields[param] = r.slot
	}
	s.storeCase(nil, param, &caseValue{param, t, "(*inputSSA)"})
	s.boundCells = map[ssa.Value]ssa.Value{}
	s.bindValue(param, param)
}

// Follow copies through captured variables only while each variable
// has one dominating initializer and no stores through another path.
func (s *setup) bindValue(value, target ssa.Value) {
	for _, use := range *value.Referrers() {
		init, ok := use.(*ssa.Store)
		if !ok || init.Val != value {
			continue
		}
		cell, ok := init.Addr.(*ssa.Alloc)
		if !ok {
			fail(s.root, init, "escaping setup binding")
		}
		if s.boundCells[cell] != nil {
			continue
		}
		s.boundCells[cell] = target
		for _, user := range *cell.Referrers() {
			if user == init {
				continue
			}
			switch x := user.(type) {
			case *ssa.DebugRef:
				continue
			case *ssa.UnOp:
				if x.Op != token.MUL {
					fail(s.root, user, "unsupported setup binding load")
				}
				s.bindValue(x, target)
			case *ssa.MakeClosure:
			default:
				fail(s.root, user, "mutable or escaping setup binding")
			}
			if !before(init, user) {
				fail(s.root, user, "setup binding used before initialization")
			}
		}
	}
}

// Use the same slots as ordinary setup stores. Later assignments can
// overwrite individual elements, and a load captures the old value.
func (s *setup) storeCase(x ssa.Instruction, addr ssa.Value, v *caseValue) {
	var store func(*caseValue, int, *record)
	store = func(v *caseValue, id int, r *record) {
		if zeroCaseField(v.typ) {
			if x != nil {
				fail(s.root, x, "cannot copy synchronization or time fields")
			}
			s.checkZeroCase = true
			s.initCode = append(s.initCode, fmt.Sprintf(`if !reflect.ValueOf(&%s).Elem().IsZero(){return m,fmt.Errorf("%%s: case input %%s must be the zero value",%q,%q)}`, v.expr, site(s.root, s.root.Pos()), types.Unalias(v.typ).String()))
			return
		}
		switch t := v.typ.Underlying().(type) {
		case *types.Struct:
			if r == nil || len(r.fields) != t.NumFields() {
				fail(s.root, x, "unknown case struct destination")
			}
			for i, child := range r.fields {
				store(v.field(i), child.slot, child)
			}
		case *types.Array:
			if r != nil && r.fields != nil {
				for i, child := range r.fields {
					store(v.element(i), child.slot, child)
				}
				return
			}
			s.charge(x, int(t.Len()))
			for i := range int(t.Len()) {
				s.initialize(setupView{field: id, low: i, element: true}, v.element(i))
			}
		default:
			s.initialize(setupView{field: id}, v)
		}
	}
	if r := s.records[addr]; r != nil {
		store(v, r.slot, r)
	} else if id, ok := s.fields[addr]; ok {
		store(v, id, nil)
	} else if dst, ok := s.views.values[addr]; ok && dst.element && scalar(v.typ) {
		s.initialize(dst, v)
	} else {
		fail(s.root, x, "unknown case destination")
	}
}

func (init initialValue) expression() string {
	if v, ok := init.value.(*caseValue); ok {
		return v.expr
	}
	return init.value.(*ssa.Const).Value.ExactString()
}

// Fold loads of an immutable pointer or function variable. The pointed-to
// data and the receiver's lock state remain live in the snapshot.
func (s *setup) captureBinding(b *body, free *ssa.FreeVar, target ssa.Value) {
	for _, user := range *free.Referrers() {
		if _, debug := user.(*ssa.DebugRef); debug {
			continue
		}
		// Nested closures can share the immutable pointer cell. Inline
		// loads of it just as we do for the enclosing actor.
		if _, ok := user.(*ssa.MakeClosure); ok && s.records[target] != nil && onlyReadsCell(free, nil) {
			if b.bound == nil {
				b.bound = map[ssa.Value]ssa.Value{}
			}
			b.bound[free] = &captureCell{Value: free, target: target}
			b.records[target] = s.records[target]
			continue
		}
		load, ok := user.(*ssa.UnOp)
		if !ok || load.Op != token.MUL {
			fail(b.fn, user, "mutable or escaping setup binding")
		}
		b.omit[load] = true
		switch target.(type) {
		case *ssa.MakeClosure, *ssa.Function:
			if b.bound == nil {
				b.bound = map[ssa.Value]ssa.Value{}
			}
			b.bound[load] = target
			if c, ok := target.(*ssa.MakeClosure); ok {
				for _, v := range c.Bindings {
					b.captures[v] = s.fields[v]
				}
			}
		default:
			if r := s.records[target]; r != nil {
				b.records[load] = r
			} else {
				b.captures[load] = s.fields[target]
			}
		}
	}
}

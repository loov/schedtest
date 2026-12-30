package compiler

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

// ZeroCaseField identifies library fields with an all-zero value in the
// model. Importing their internal fields or copying a lock into the
// snapshot would expose the host implementation.
func ZeroCaseField(t types.Type) bool {
	return isMutex(t) || isRWMutex(t) || isWaitGroup(t) || AtomicScalar(t) != nil || isOnce(t) || IsTime(t)
}

// A scalar case can have a local or instantiated name. Keep its SSA
// type for dispatch and diagnostics, but use the underlying Go value
// for the input, world field and any register that reads it.
func (e *emitter) caseScalar(t types.Type) bool {
	if len(e.root.Params) != 2 || scalar(t) || !scalar(t.Underlying()) {
		return false
	}
	arg := types.Unalias(e.root.Params[1].Type())
	if ptr, ok := arg.(*types.Pointer); ok {
		arg = ptr.Elem()
	}
	return types.Identical(t, arg)
}

func (e *emitter) caseLoad(b *body, v ssa.Value) bool {
	load, ok := v.(*ssa.UnOp)
	if !ok || load.Op != token.MUL || !e.caseScalar(v.Type()) {
		return false
	}
	id, ok := b.captures[load.X]
	return ok && types.Identical(e.types[id], v.Type().Underlying())
}

// CaseLayout returns a type the generated factory can name. Spell out
// local and instantiated roots, preserving tags and embedded fields.
// A nested named field must retain its identity for the conversion.
func CaseLayout(param *ssa.Parameter, allow func(*types.Named) bool, budget *int) (types.Type, error) {
	pkg := param.Parent().Pkg.Pkg
	t := types.Unalias(param.Type())
	ptr, indirect := t.(*types.Pointer)
	if indirect {
		t = types.Unalias(ptr.Elem())
	}
	visible := func(x *types.Named) bool {
		return x.Obj().Parent() == pkg.Scope() && x.TypeArgs().Len() == 0
	}
	root, named := t.(*types.Named)
	var check func(types.Type, bool) (types.Type, error)
	check = func(t types.Type, spell bool) (types.Type, error) {
		*budget--
		if *budget < 0 {
			return nil, fmt.Errorf("setup exceeds expansion budget")
		}
		switch x := types.Unalias(t).(type) {
		case *types.Named:
			if x.Obj().Pkg() != pkg || allow == nil || !allow(x) {
				return nil, fmt.Errorf("need a package-local case type without contracts")
			}
			if x == root && scalar(x.Underlying()) {
				return x.Underlying(), nil
			}
			if _, ok := x.Underlying().(*types.Struct); !ok {
				return nil, fmt.Errorf("need a scalar or struct case")
			}
			if spell && !visible(x) {
				if x != root {
					return nil, fmt.Errorf("cannot name nested case field type")
				}
				return check(x.Underlying(), true)
			}
			_, err := check(x.Underlying(), false)
			return x, err
		case *types.Struct:
			var fields []*types.Var
			var tags []string
			for field := range x.Fields() {
				_, alias := field.Type().(*types.Alias)
				if field.Name() == "_" || spell && field.Embedded() && alias {
					return nil, fmt.Errorf("need explicit case fields")
				}
				if indirect && named && visible(root) && ZeroCaseField(field.Type()) {
					*budget--
					if *budget < 0 {
						return nil, fmt.Errorf("setup exceeds expansion budget")
					}
					continue
				}
				ft, err := check(field.Type(), spell)
				if err != nil {
					return nil, err
				}
				if spell {
					tags = append(tags, x.Tag(len(fields)))
					fields = append(fields, types.NewField(field.Pos(), field.Pkg(), field.Name(), ft, field.Embedded()))
				}
			}
			if spell {
				return types.NewStruct(fields, tags), nil
			}
			return x, nil
		case *types.Array:
			if recordArray(x) {
				elem, err := check(x.Elem(), spell)
				if err != nil {
					return nil, err
				}
				return types.NewArray(elem, x.Len()), nil
			}
			if scalarArray(x) {
				return x, nil
			}
		case *types.Basic:
			if scalar(x) {
				return x, nil
			}
		}
		return nil, fmt.Errorf("unsupported case input %s", t)
	}
	return check(t, true)
}

func (s *setup) bindCase(param *ssa.Parameter) {
	layout, err := CaseLayout(param, s.allowStruct, &s.budget)
	if err != nil {
		fail(s.root, nil, err.Error())
	}
	t := types.Unalias(param.Type())
	ptr, indirect := t.(*types.Pointer)
	arg := layout
	if indirect {
		t = types.Unalias(ptr.Elem())
		arg = types.NewPointer(arg)
	}
	s.parameter = types.TypeString(arg, func(*types.Package) string { return "" })
	if !indirect {
		s.values[param] = &caseValue{param, t, "inputSSA"}
		return
	}
	// Copy the pointee into one set of world slots. Captured copies
	// of the pointer refer to these slots, never to the caller's data.
	s.values[param] = param
	r := s.record(nil, layout)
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
		switch target.(type) {
		case *ssa.Call, *ssa.MakeInterface:
			if cell.Block() != init.Block() {
				fail(s.root, init, "constructor binding needs a single initialization")
			}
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
		if ZeroCaseField(v.typ) {
			if x != nil {
				fail(s.root, x, "cannot copy synchronization or time fields")
			}
			s.checkZeroCase = true
			s.initCode = append(s.initCode, Fragment(`if !@reflect.ValueOf(&%s).Elem().IsZero(){return m,@fmt.Errorf("%%s: case input %%s must be the zero value",%q,%q)}`, v.expr, site(s.root, s.root.Pos()), types.Unalias(v.typ).String()))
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
		case *ssa.MakeClosure, *ssa.Function, *setupLocker:
			if b.bound == nil {
				b.bound = map[ssa.Value]ssa.Value{}
			}
			b.bound[load] = target
			if c, ok := target.(*ssa.MakeClosure); ok {
				for i, v := range c.Bindings {
					id := s.fields[v]
					b.captures[v] = id
					if s.sharedMemory && s.channels[id] != nil {
						// Check the callback's original free variable and
						// schedule the load at its expanded address.
						cell := c.Fn.(*ssa.Function).FreeVars[i]
						b.staticCell(b.fn, load, cell, v)
						b.staticCells[v] = b.staticCells[cell]
					}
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

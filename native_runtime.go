package schedtest

import (
	"go/types"
	"reflect"
	"runtime"
	"sync"
)

// Runtime errors store type descriptors, including for two local
// declarations with the same spelling. Only compare types whose actual
// Go descriptor we can obtain without guessing from a printed name.
type projectedTypes struct {
	assertion          bool
	from, concrete, to reflect.Type
	unsupported        types.Type
}

func (p *modelExecution) projectTypes(from, concrete, to types.Type) projectedTypes {
	r := projectedTypes{assertion: to != nil}
	lookup := func(t types.Type) reflect.Type {
		if t == nil {
			return nil
		}
		typ := p.nativeType(t)
		if typ == nil {
			r.unsupported = t
		}
		return typ
	}
	r.from, r.concrete, r.to = lookup(from), lookup(concrete), lookup(to)
	return r
}

func (p *modelExecution) nativeType(t types.Type) reflect.Type {
	switch u := types.Unalias(t).(type) {
	case *types.Basic:
		if u.Kind() != types.UnsafePointer && u.Info()&types.IsUntyped == 0 {
			return reflect.TypeOf(p.formatArg(u, 0))
		}
	case *types.Interface:
		if u.Empty() {
			return reflect.TypeFor[any]()
		}
	case *types.Named:
		if types.Identical(u, errorType) {
			return reflect.TypeFor[error]()
		}
	case *types.Pointer:
		if e := p.nativeType(u.Elem()); e != nil {
			return reflect.PointerTo(e)
		}
	case *types.Slice:
		if e := p.nativeType(u.Elem()); e != nil {
			return reflect.SliceOf(e)
		}
	case *types.Map:
		k, e := p.nativeType(u.Key()), p.nativeType(u.Elem())
		if k != nil && e != nil {
			return reflect.MapOf(k, e)
		}
	}
	return nil
}

var nativeUnhashableType = sync.OnceValue(func() (typ reflect.Type) {
	defer func() { typ = reflect.TypeOf(recover()) }()
	var m map[any]int
	_ = m[[]int{}]
	return nil
})

// As with bounds errors, require the runtime layout we know. A runtime
// descriptor is the pointer held by the corresponding reflect.Type.
func (r projectedTypes) matches(raw any) bool {
	v := reflect.ValueOf(raw)
	if !v.IsValid() {
		return false
	}
	if r.assertion {
		if v.Type() != reflect.TypeFor[*runtime.TypeAssertionError]() || v.IsNil() {
			return false
		}
		v = v.Elem()
	} else if v.Type() != nativeUnhashableType() {
		return false
	}
	if v.Kind() != reflect.Struct {
		return false
	}
	field := func(name string, t reflect.Type) bool {
		f := v.FieldByName(name)
		if f.Kind() != reflect.Pointer {
			return false
		}
		if t == nil {
			return f.IsNil()
		}
		d := reflect.ValueOf(t)
		return d.Kind() == reflect.Pointer && f.Pointer() == d.Pointer()
	}
	if r.assertion {
		return field("_interface", r.from) && field("concrete", r.concrete) && field("asserted", r.to)
	}
	return field("typ", r.concrete)
}

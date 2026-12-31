package native

import (
	"go/token"
	"go/types"
	"reflect"
	"strings"

	"github.com/loov/schedtest/internal/gosource"
)

// jsonReach finds the methods that encoding/json calls while it writes or
// reads a value. The package calls a method with a pointer receiver only on
// a value that it can address, and leaves the fields to a type that has a
// method of its own. TestNativeJSONReach compares this with the installed
// version.
type jsonReach struct {
	*source
	write bool // for Marshal rather than Unmarshal
	add   func(*types.Func)
	seen  map[jsonValue]bool
	fails bool // a method was found that can return an error
}

// jsonValue is a value that encoding/json gets to.
type jsonValue struct {
	typ     types.Type
	pointed bool // the package can take its address
	key     bool // of a map
	inlined bool // an embedded struct, whose own methods are not called
}

// jsonMethod is a method that encoding/json looks for. Without a signature,
// which names a type of another package, only the counts have to match.
type jsonMethod struct {
	name            string
	params, results int
	sig             *types.Signature
}

// jsonMethods lists the methods in the order that encoding/json tries them,
// first the ones for a whole value and then the ones that map keys use too.
var jsonMethods = func() map[bool][2][]jsonMethod {
	bytes := types.NewSlice(types.Typ[types.Byte])
	err := types.Universe.Lookup("error").Type()
	signature := func(params, results []types.Type) *types.Signature {
		tuple := func(list []types.Type) *types.Tuple {
			var vars []*types.Var
			for _, t := range list {
				vars = append(vars, types.NewParam(token.NoPos, nil, "", t))
			}
			return types.NewTuple(vars...)
		}
		return types.NewSignatureType(nil, nil, nil, tuple(params), tuple(results), false)
	}
	encode := signature(nil, []types.Type{bytes, err})
	decode := signature([]types.Type{bytes}, []types.Type{err})
	return map[bool][2][]jsonMethod{
		true:  {{{"MarshalJSONTo", 1, 1, nil}, {"MarshalJSON", 0, 2, encode}}, {{"AppendText", 1, 2, nil}, {"MarshalText", 0, 2, encode}}},
		false: {{{"UnmarshalJSONFrom", 1, 1, nil}, {"UnmarshalJSON", 1, 1, decode}}, {{"UnmarshalText", 1, 1, decode}}},
	}
}()

// jsonMethods calls add for the methods that the function fn of encoding/json
// may call on a value of type t.
func (s *source) jsonMethods(fn *types.Func, t types.Type, add func(*types.Func)) {
	writes, reads := true, true
	switch fn.Name() {
	case "Marshal", "MarshalIndent", "Encode":
		reads = false
	case "Unmarshal", "Decode":
		writes = false
	}
	if writes {
		w := &jsonReach{source: s, write: true, add: add, seen: map[jsonValue]bool{}}
		w.visit(jsonValue{typ: t})
	}
	if !reads {
		return
	}
	switch t.Underlying().(type) {
	case *types.Pointer, *types.Interface:
		r := &jsonReach{source: s, add: add, seen: map[jsonValue]bool{}}
		r.visit(jsonValue{typ: t})
	}
}

func (w *jsonReach) visit(v jsonValue) {
	v.typ = types.Unalias(v.typ)
	if w.seen[v] {
		return
	}
	w.seen[v] = true
	switch u := v.typ.Underlying().(type) {
	case *types.Interface:
		// An interface can hold *T and, if T implements it, a copy of T.
		// Marshal cannot take the address of that copy. A method of *T
		// that hides fields of the pointee may leave the copy's visible.
		for _, held := range w.holds(u) {
			w.visit(jsonValue{typ: held, pointed: true, key: v.key})
			if w.write && implements(types.NewMethodSet(held), u) {
				w.visit(jsonValue{typ: held, key: v.key})
			}
		}
		return
	case *types.Pointer:
		w.visit(jsonValue{typ: u.Elem(), pointed: true, key: v.key})
		return
	}
	if !v.inlined && w.methods(v) || v.key {
		return
	}
	switch u := v.typ.Underlying().(type) {
	case *types.Slice:
		w.visit(jsonValue{typ: u.Elem(), pointed: true})
	case *types.Array:
		w.visit(jsonValue{typ: u.Elem(), pointed: v.pointed})
	case *types.Map:
		// Unmarshal decodes into new variables and Marshal copies the
		// entries, which hides the methods with pointer receivers.
		w.visit(jsonValue{typ: u.Key(), pointed: !w.write, key: true})
		w.visit(jsonValue{typ: u.Elem(), pointed: !w.write})
	case *types.Struct:
		for i := range u.NumFields() {
			w.field(u.Field(i), reflect.StructTag(u.Tag(i)).Get("json"), v.pointed)
		}
	}
}

// field visits a field of a struct that has the given address and tag.
func (w *jsonReach) field(f *types.Var, tag string, pointed bool) {
	if tag == "-" {
		return
	}
	name, options, _ := strings.Cut(tag, ",")
	var embed, omitZero bool
	for opt := range strings.SplitSeq(options, ",") {
		switch opt {
		case "embed", "'embed'":
			embed = true
		case "omitzero", "'omitzero'":
			omitZero = true
		}
	}
	inner := jsonValue{typ: f.Type(), pointed: pointed, inlined: true}
	if ptr, ok := types.Unalias(f.Type()).(*types.Pointer); ok {
		inner.typ, inner.pointed = ptr.Elem(), true
	}
	_, nested := inner.typ.Underlying().(*types.Struct)
	if !f.Exported() && !(f.Embedded() && nested) {
		return
	}
	if nested && (f.Embedded() || embed) {
		w.visit(inner)
		// Versions that ignore the embed option still call the
		// methods of a named field.
		if f.Embedded() && name == "" {
			return
		}
	}
	if w.write && omitZero {
		w.zero(f.Type())
	}
	w.visit(jsonValue{typ: f.Type(), pointed: pointed})
}

var isZeroSignature = types.NewSignatureType(nil, nil, nil, nil,
	types.NewTuple(types.NewVar(token.NoPos, nil, "", types.Typ[types.Bool])), false)

// zero adds the IsZero method for a field of type t. The package copies a
// value that it cannot address.
func (w *jsonReach) zero(t types.Type) {
	list := []types.Type{t}
	if iface, ok := t.Underlying().(*types.Interface); ok {
		if types.NewMethodSet(t).Lookup(nil, "IsZero") == nil {
			return
		}
		list = w.holds(iface)
	}
	for _, t := range list {
		if _, ok := t.Underlying().(*types.Pointer); !ok {
			t = types.NewPointer(t)
		}
		if m := types.NewMethodSet(t).Lookup(nil, "IsZero"); m != nil {
			if fn, ok := m.Obj().(*types.Func); ok && gosource.MayMatchMethod(fn.Signature(), isZeroSignature) {
				w.add(fn)
			}
		}
	}
}

// methods adds the methods that the package calls on v itself and reports
// whether one of them replaces the visit of its fields and elements.
func (w *jsonReach) methods(v jsonValue) bool {
	if b, ok := v.typ.Underlying().(*types.Basic); ok && w.write && v.key && b.Info()&types.IsString != 0 {
		return true // written as it is
	}
	t := v.typ
	if v.pointed {
		t = types.NewPointer(t)
	}
	set := types.NewMethodSet(t)
	for i, group := range jsonMethods[w.write] {
		if i == 0 && v.key {
			continue
		}
		for _, want := range group {
			fn := want.lookup(set)
			if fn == nil {
				continue
			}
			w.addMethod(fn)
			if v.key && !w.write {
				// Some versions check for UnmarshalText but then prefer
				// UnmarshalJSON, which has the same signature.
				want.name = "UnmarshalJSON"
				if json := want.lookup(set); json != nil {
					w.addMethod(json)
				}
			}
			// The other methods can defer to the next one. Which of them
			// the package knows depends on the version.
			sig := fn.Signature()
			if fn.Pkg() == w.pkg && want.sig != nil && types.Identical(types.NewSignatureType(nil, nil, nil, sig.Params(), sig.Results(), false), want.sig) {
				return true
			}
		}
	}
	return false
}

func (want jsonMethod) lookup(set *types.MethodSet) *types.Func {
	m := set.Lookup(nil, want.name)
	if m == nil {
		return nil
	}
	fn, ok := m.Obj().(*types.Func)
	if !ok {
		return nil
	}
	sig := fn.Signature()
	if sig.Params().Len() != want.params || sig.Results().Len() != want.results ||
		want.sig != nil && !gosource.MayMatchMethod(sig, want.sig) {
		return nil
	}
	return fn
}

func (w *jsonReach) addMethod(fn *types.Func) {
	w.add(fn)
	w.failed()
	if fn.Pkg() != w.pkg {
		// Its body may pass what the type holds to the package.
		if named, ok := types.Unalias(pointee(fn.Signature().Recv().Type())).(*types.Named); ok {
			for arg := range named.TypeArgs().Types() {
				w.visit(jsonValue{typ: arg, pointed: true})
			}
		}
	}
}

// failed adds the methods that errors.Is calls on an error from a method.
func (w *jsonReach) failed() {
	if w.fails {
		return
	}
	w.fails = true
	for _, held := range w.holds(types.Universe.Lookup("error").Type().Underlying().(*types.Interface)) {
		set := types.NewMethodSet(types.NewPointer(held))
		for _, want := range asserts["errors"].methods {
			if m := set.Lookup(nil, want.name); m != nil {
				if fn, ok := m.Obj().(*types.Func); ok && want == (assertion{fn.Name(), fn.Signature().Params().Len(), fn.Signature().Results().Len()}) {
					w.add(fn)
				}
			}
		}
	}
}

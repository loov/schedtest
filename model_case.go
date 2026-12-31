package schedtest

import (
	"fmt"
	"go/types"
	"reflect"

	"github.com/loov/schedtest/internal/modelruntime"
	"github.com/loov/schedtest/internal/statekey"
	"golang.org/x/tools/go/ssa"
)

// invariant finds the Invariant method on a scenario's pointer input, if
// present.
func invariant(root *ssa.Function) *ssa.Function {
	if len(root.Params) != 2 {
		return nil
	}
	typ, ok := types.Unalias(root.Params[1].Type()).(*types.Pointer)
	if !ok {
		return nil
	}
	method := types.NewMethodSet(typ).Lookup(nil, "Invariant")
	if method == nil {
		return nil
	}
	sig := method.Obj().Type().(*types.Signature)
	if sig.Params().Len() != 0 || sig.Results().Len() != 1 || !types.Identical(sig.Results().At(0).Type(), types.Typ[types.Bool]) {
		return nil
	}
	return root.Prog.MethodValue(method)
}

// input copies a case into model memory and returns the scenario argument.
func (v *executor) input(t types.Type, input reflect.Value) int64 {
	ptr, indirect := types.Unalias(t).(*types.Pointer)
	if indirect {
		if special(ptr.Elem()) == "github.com/loov/schedtest.History" {
			panic("use CompileLinear with History")
		}
		if input.Kind() != reflect.Pointer {
			panic("case input must be a pointer")
		}
		if input.IsNil() {
			panic("nil case input")
		}
		t = ptr.Elem()
		input = input.Elem()
	}
	if !input.IsValid() {
		panic("missing case input")
	}
	// A source overlay can change the fields or widths of the input.
	if !v.sameType(t, input.Type()) {
		panic(modelruntime.Limitation(fmt.Sprintf("case input %s does not match the layout of %s", input.Type(), t)))
	}
	n := width(t)
	addr := v.allocate(n, t)
	v.labels[addr] = "input"
	v.copyInput(addr, t, input)
	if indirect {
		return addr
	}
	return v.read(addr, n)
}

// copyInput writes the fields and elements of a Go value into the model's word
// layout.
func (v *executor) copyInput(addr int64, t types.Type, x reflect.Value) {
	// Read narrow numbers from their original storage. Float and Complex
	// widen the value and can quiet a signaling NaN. Take a single copy
	// before descending into fields that reflection cannot set.
	if !x.CanAddr() && statekey.NeedsCheck(x.Type()) {
		tmp := reflect.New(x.Type()).Elem()
		tmp.Set(x)
		x = tmp
	}
	v.copyFields(addr, t, x)
}

func (v *executor) copyFields(addr int64, t types.Type, x reflect.Value) {
	switch u := t.Underlying().(type) {
	case *types.Struct:
		if _, opaque := opaqueLayout(t); opaque {
			// The model gives library structs such as sync.Mutex or
			// atomic.Int64 their own layout, so only their zero value,
			// which allocate already wrote, has a known encoding.
			if !x.IsZero() {
				panic(fmt.Sprintf("case input %s must be the zero value", types.Unalias(t)))
			}
			return
		}
		for i := range u.NumFields() {
			ft := u.Field(i).Type()
			v.copyFields(addr, ft, x.Field(i))
			addr += width(ft)
		}
		return
	case *types.Array:
		for i := range x.Len() {
			v.copyFields(addr, u.Elem(), x.Index(i))
			addr += width(u.Elem())
		}
		return
	case *types.Basic:
		switch {
		case u.Kind() == types.Float32:
			v.Store(addr, int64(*(*uint32)(x.Addr().UnsafePointer())))
		case u.Kind() == types.Complex64:
			bits := *(*[2]uint32)(x.Addr().UnsafePointer())
			v.Store(addr, v.pairWord(int64(bits[0]), int64(bits[1])))
		case u.Info()&types.IsFloat != 0:
			v.Store(addr, floatWord(u.Kind(), x.Float()))
		case u.Info()&types.IsComplex != 0:
			v.Store(addr, v.complexWord(u.Kind(), x.Complex()))
		case u.Info()&types.IsBoolean != 0:
			v.Store(addr, boolWord(x.Bool()))
		case u.Info()&types.IsString != 0:
			v.Store(addr, v.str(x.String()))
		case u.Info()&types.IsUnsigned != 0:
			v.Store(addr, int64(x.Uint()))
		case u.Info()&types.IsInteger != 0:
			v.Store(addr, x.Int())
		default:
			panic(modelruntime.Limitation("unsupported case scalar " + t.String()))
		}
		return
	}
	panic(modelruntime.Limitation(fmt.Sprintf("unsupported case input %s", t)))
}

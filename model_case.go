package schedtest

import (
	"fmt"
	"go/types"
	"reflect"

	"golang.org/x/tools/go/ssa"
)

func invariant(root *ssa.Function) *ssa.Function {
	if len(root.Params) != 2 {
		return nil
	}
	typ, ok := root.Params[1].Type().(*types.Pointer)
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

func (v *Executor) input(t types.Type, input reflect.Value) int64 {
	ptr, indirect := t.(*types.Pointer)
	if indirect {
		if special(ptr.Elem()) == "github.com/loov/schedtest.History" {
			if input.Kind() != reflect.Slice {
				panic("use CompileLinear with History")
			}
			op := input.Type().Elem()
			for _, name := range []string{"Input", "Output"} {
				f, _ := op.FieldByName(name)
				historyWidth(f.Type)
			}
			v.historyAddr = v.allocate(1, types.Typ[types.Int])
			return v.historyAddr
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
	addr := v.allocate(width(t), t)
	v.labels[addr] = "input"
	v.copyInput(addr, t, input)
	if indirect {
		return addr
	}
	return v.read(addr, t)
}

func (v *Executor) copyInput(addr int64, t types.Type, x reflect.Value) {
	switch u := t.Underlying().(type) {
	case *types.Struct:
		if special(t) == "sync.Mutex" || special(t) == "sync.Cond" || special(t) == "time.Time" || special(t) == "time.Timer" {
			break
		}
		for i := range u.NumFields() {
			ft := u.Field(i).Type()
			v.copyInput(addr, ft, x.Field(i))
			addr += width(ft)
		}
		return
	case *types.Array:
		for i := range x.Len() {
			v.copyInput(addr, u.Elem(), x.Index(i))
			addr += width(u.Elem())
		}
		return
	case *types.Basic:
		switch {
		case u.Info()&types.IsBoolean != 0:
			v.Store(addr, boolWord(x.Bool()))
		case u.Info()&types.IsString != 0:
			v.Store(addr, v.str(x.String()))
		case u.Info()&types.IsUnsigned != 0:
			v.Store(addr, int64(x.Uint()))
		case u.Info()&types.IsInteger != 0:
			v.Store(addr, x.Int())
		default:
			panic("unsupported case scalar " + t.String())
		}
		return
	}
	panic(fmt.Sprintf("unsupported case input %s", t))
}

package model

import (
	"fmt"
	"go/types"
	"reflect"
	"testing"

	"github.com/loov/schedtest"
	"golang.org/x/tools/go/ssa"
)

// Both runs the same setup in two separately selectable subtests.
// Use scenarios with the same clock assumptions in both runners.
func Both(t *testing.T, setup func(*schedtest.Scenario)) {
	t.Helper()
	t.Run("native", func(t *testing.T) { schedtest.Test(t, setup) })
	t.Run("model", func(t *testing.T) { Test(t, setup) })
}

// TestCase supplies a table entry to a copied scenario. A pointer to
// a struct is copied into the machine. Its Invariant() bool method, if
// present, is checked after each transition.
func TestCase[T any](t *testing.T, input T, setup func(*schedtest.Scenario, T), options ...schedtest.Option) schedtest.Stats {
	t.Helper()
	m, err := CompileCase(input, setup)
	if err != nil {
		t.Fatal(err)
	}
	return search(t, m, options)
}

// CompileCase accepts scalars, arrays and structs of supported scalars,
// or one pointer to such a value.
func CompileCase[T any](input T, setup func(*schedtest.Scenario, T)) (schedtest.Machine[State], error) {
	return Config{}.compile(setup, reflect.ValueOf(input))
}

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

func (v *vm) input(t types.Type, input reflect.Value) word {
	ptr, indirect := t.(*types.Pointer)
	if indirect {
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

func (v *vm) copyInput(addr word, t types.Type, x reflect.Value) {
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
			v.put(addr, flag(x.Bool()))
		case u.Info()&types.IsString != 0:
			v.put(addr, v.str(x.String()))
		case u.Info()&types.IsUnsigned != 0:
			v.put(addr, word(x.Uint()))
		case u.Info()&types.IsInteger != 0:
			v.put(addr, x.Int())
		default:
			panic("unsupported case scalar " + t.String())
		}
		return
	}
	panic(fmt.Sprintf("unsupported case input %s", t))
}

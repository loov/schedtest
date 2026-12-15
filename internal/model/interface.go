package model

import (
	"go/types"
	"strings"

	"golang.org/x/tools/go/ssa"
)

// Opaque backing words can contain machine-local tuple IDs. Keep them
// out of comparisons of scalar Go fields between independently interned heaps.
var opaque = types.NewPointer(types.Typ[types.Int64])

type dispatch struct {
	typ     types.Type
	methods map[string]*ssa.Function
}

func (a *analysis) methods(i *ssa.MakeInterface, visit func(*ssa.Function, []string), path []string, report func(string)) {
	t := i.X.Type()
	id := 0
	for j, impl := range a.tables {
		if types.Identical(t, impl.typ) {
			id = j + 1
			break
		}
	}
	if id == 0 {
		a.tables = append(a.tables, dispatch{t, map[string]*ssa.Function{}})
		id = len(a.tables)
	}
	a.box[i] = word(id)
	concrete := types.NewMethodSet(t)
	iface := types.NewMethodSet(i.Type())
	for j := range iface.Len() {
		method := iface.At(j).Obj()
		sel := concrete.Lookup(method.Pkg(), method.Name())
		fn := i.Parent().Prog.MethodValue(sel)
		buildPackage(fn)
		if fn == nil || len(fn.Blocks) == 0 {
			report("unsupported external method " + method.Name())
			continue
		}
		a.tables[id-1].methods[method.Id()] = fn
		visit(fn, path)
	}
}

func (v *vm) method(c *ssa.CallCommon) (word, []word) {
	x := v.eval(c.Value)
	if x == 0 {
		panic("nil receiver for " + c.Method.Name())
	}
	box := v.values[-stackBase-x]
	fn := v.tables[box[0]-1].methods[c.Method.Id()]
	if fn == nil {
		panic("missing method " + c.Method.Name())
	}
	return v.pack(v.function(fn).id), v.arguments([]word{box[1]}, c.Args)
}

// Empty interfaces passed to modeled value APIs need the same dynamic
// type tag as interface method receivers. Scenario callbacks and assertion
// arguments have their own calling conventions.
func dynamicBox(i *ssa.MakeInterface) bool {
	for _, use := range *i.Referrers() {
		switch ref := use.(type) {
		case ssa.CallInstruction:
			c := ref.Common()
			name := intrinsic(c.StaticCallee())
			if strings.HasPrefix(name, "atomic.") && strings.HasSuffix(name, "Value") || name == "context.WithValue" || c.IsInvoke() && special(c.Value.Type()) == "context.Context" && c.Method.Name() == "Value" {
				return true
			}
		case *ssa.BinOp:
			return true
		}
	}
	return false
}

func (v *vm) dynamicType(x word) word {
	if x >= -stackBase {
		panic("missing dynamic type")
	}
	return v.values[-stackBase-x][0]
}

func (g *collector) boxed(x word) word {
	if x >= -stackBase {
		return x
	}
	box := g.values[-stackBase-x]
	value := g.value(g.tables[box[0]-1].typ, box[1])
	return -stackBase - g.pack(box[0], value)
}

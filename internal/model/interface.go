package model

import (
	"go/types"

	"golang.org/x/tools/go/ssa"
)

// Opaque backing words can contain machine-local tuple IDs. Keep them
// out of comparisons of scalar Go fields between independently interned heaps.
var opaque = types.NewPointer(types.Typ[types.Int64])

type dispatch struct {
	typ     types.Type
	methods map[string]*ssa.Function
}

func (a *analysis) boxType(i *ssa.MakeInterface) {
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
}

// Discover only the methods invoked through reachable interfaces. A
// type assertion alone need not pull in every method on the receiver.
func (a *analysis) resolveMethods(root *ssa.Function, visit func(*ssa.Function, []string)) []string {
	var issues []string
	for {
		count := len(a.functions)
		for _, fn := range a.functions {
			for _, block := range fn.Blocks {
				for _, ins := range block.Instrs {
					call, ok := ins.(ssa.CallInstruction)
					if !ok || !call.Common().IsInvoke() {
						continue
					}
					c := call.Common()
					if special(c.Value.Type()) == "context.Context" {
						continue
					}
					iface := c.Value.Type().Underlying().(*types.Interface)
					for _, d := range a.tables {
						if _, done := d.methods[c.Method.Id()]; done || !types.Implements(d.typ, iface) {
							continue
						}
						sel := types.NewMethodSet(d.typ).Lookup(c.Method.Pkg(), c.Method.Name())
						target := root.Prog.MethodValue(sel)
						buildPackage(target)
						d.methods[c.Method.Id()] = target
						if target == nil || len(target.Blocks) == 0 {
							issues = append(issues, "unsupported external method "+c.Method.Name())
							continue
						}
						visit(target, []string{fn.String()})
					}
				}
			}
		}
		if count == len(a.functions) {
			return issues
		}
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
		case *ssa.Panic:
			return false
		case *ssa.Store:
			name := varargCall(ref)
			if name == "schedtest.Scenario.Go" || assertion(name) {
				return false
			}
		case ssa.CallInstruction:
			name := intrinsic(ref.Common().StaticCallee())
			if name == "schedtest.Scenario.Go" || name == "schedtest.Scenario.Group" {
				return false
			}
		}
	}
	return true
}

func (v *vm) dynamicType(x word) word {
	if x >= -stackBase {
		panic("missing dynamic type")
	}
	return v.values[-stackBase-x][0]
}

func (g *collector) boxed(x word) word {
	if x < errorTag {
		return errorTag - g.address(errorTag-x)
	}
	if x >= -stackBase {
		return x
	}
	box := g.values[-stackBase-x]
	value := g.value(g.tables[box[0]-1].typ, box[1])
	return -stackBase - g.pack(box[0], value)
}

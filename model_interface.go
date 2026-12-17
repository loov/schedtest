package schedtest

import (
	"go/types"

	"golang.org/x/tools/go/ssa"
)

// Opaque backing words can contain machine-local tuple IDs. Keep them
// out of comparisons of scalar Go fields between independently interned heaps.
var opaque = types.NewPointer(types.Typ[types.Int64])

// dispatch pairs a concrete receiver type with the methods the scenario can
// invoke.
type dispatch struct {
	typ     types.Type
	methods map[string]*ssa.Function
}

// boxType assigns a shared dispatch table to all boxes of the same Go type.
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
	a.box[i] = int64(id)
}

// resolveMethods follows methods invoked through reachable interfaces. A type
// assertion alone needs no method bodies.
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
					iface := c.Value.Type().Underlying().(*types.Interface)
					for _, d := range a.tables {
						if _, done := d.methods[c.Method.Id()]; done || !types.Implements(d.typ, iface) {
							continue
						}
						sel := types.NewMethodSet(d.typ).Lookup(c.Method.Pkg(), c.Method.Name())
						target := root.Prog.MethodValue(sel)
						buildPackage(target)
						d.methods[c.Method.Id()] = target
						if intrinsic(target) == "syscall.Errno.Error" {
							continue
						}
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

// method resolves an interface call and prepares its receiver and arguments.
func (v *Executor) method(c *ssa.CallCommon) (int64, []int64) {
	x := v.eval(c.Value)
	if x == 0 {
		panic("nil receiver for " + c.Method.Name())
	}
	box := v.values[-stackBase-x]
	fn := v.tables[box[0]-1].methods[c.Method.Id()]
	if fn == nil {
		panic("missing method " + c.Method.Name())
	}
	return v.pack(v.function(fn).id), v.arguments([]int64{box[1]}, c.Args)
}

// dynamicBox identifies values that need a concrete type tag for a modeled
// API. Callbacks and assertion arguments use their own encodings.
func dynamicBox(i *ssa.MakeInterface) bool {
	for _, use := range *i.Referrers() {
		switch ref := use.(type) {
		case *ssa.Panic:
			return false
		case *ssa.Store:
			if assertion(varargCall(ref)) {
				return false
			}
		}
	}
	return true
}

// dynamicType reads the concrete type tag from a boxed interface value.
func (v *Executor) dynamicType(x int64) int64 {
	if x >= -stackBase {
		panic("missing dynamic type")
	}
	return v.values[-stackBase-x][0]
}

// boxed relocates an interface payload or error node and preserves its tag.
func (g *collector) boxed(x int64) int64 {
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

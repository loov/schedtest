package typed

import (
	"go/constant"
	"go/types"

	codegen "github.com/loov/schedtest/internal/compiler"
	"golang.org/x/tools/go/ssa"
)

type groupOps struct {
	typ             types.Type
	add, done, wait types.Object
}

func groupMethods(prog *ssa.Program) groupOps {
	pkg := prog.ImportedPackage("sync")
	if pkg == nil {
		return groupOps{}
	}
	t := pkg.Pkg.Scope().Lookup("WaitGroup").Type()
	return groupOps{t, syncMethod(t, "Add"), syncMethod(t, "Done"), syncMethod(t, "Wait")}
}

func syncMethod(t types.Type, name string) types.Object {
	obj, _, _ := types.LookupFieldOrMethod(types.NewPointer(t), false, nil, name)
	return obj
}

func (c *compiler) groupOperation(x ssa.CallInstruction) (types.Object, *cell) {
	call := x.Common()
	if c.group.typ == nil || len(call.Args) == 0 || call.StaticCallee() == nil {
		return nil, nil
	}
	v := c.cells[call.Args[0]]
	if v == nil || !types.Identical(v.typ, c.group.typ) {
		return nil, nil
	}
	op := call.StaticCallee().Object()
	switch op {
	case c.group.add, c.group.done, c.group.wait:
		return op, v
	}
	return nil, nil
}

// The Go counter is a signed 32-bit word, even on a 64-bit host.
// A setup Wait can pass only if earlier operations brought it to zero.
func (c *compiler) initialGroup(x *ssa.Call) bool {
	op, v := c.groupOperation(x)
	if v == nil {
		return false
	}
	var n int64
	if v.initial != nil {
		n, _ = constant.Int64Val(v.initial.Value)
	}
	switch op {
	case c.group.wait:
		return n == 0
	case c.group.done:
		n--
	case c.group.add:
		k := c.known(x.Call.Args[1])
		if k == nil {
			return false
		}
		delta, ok := constant.Int64Val(k.Value)
		if !ok {
			return false
		}
		n = int64(int32(n + delta))
	}
	if n < 0 {
		return false
	}
	v.initial = ssa.NewConst(constant.MakeInt64(n), types.Typ[types.Int32])
	return true
}

func (c *compiler) groupCall(x *ssa.Call) bool {
	op, v := c.groupOperation(x)
	if v == nil {
		return false
	}
	switch op {
	case c.group.wait:
		c.pause(x, "WaitGroup.Wait", 1)
		c.blocked[c.pc[x]] = v
	case c.group.add:
		c.pause(x, "WaitGroup.Add", 1)
		c.gaps[x] = true
	}
	return true
}

func (c *compiler) emitGroup(x *ssa.Call, op types.Object, v *cell) {
	if op == c.group.wait {
		if len(c.gaps) > 0 {
			c.line("acted=true")
		}
		return
	}
	if op == c.group.add {
		c.line("{var delta int=%s; w.Shared.%s+=int32(delta)}", c.expr(x.Call.Args[1]), v.field)
	} else {
		c.line("w.Shared.%s--", v.field)
	}
	c.line("if w.Shared.%s<0{", v.field)
	c.fail(groupPanic(x))
	c.line("}")
	if len(c.gaps) > 0 {
		c.line("if w.Shared.%s==0{acted=true}", v.field)
	}
}

func groupPanic(x ssa.CallInstruction) fault {
	const reason = "sync: negative WaitGroup counter"
	return fault{text: codegen.AssertionPrefix(x.Parent(), x.Pos()) + reason, panicType: "string", raised: ssa.NewConst(constant.MakeString(reason), types.Typ[types.String])}
}

func (c *compiler) bindGroups(src *codegen.Source) {
	started := false
	for _, g := range c.offers {
		v := c.blocked[g.pc]
		if v == nil || c.group.typ == nil || !types.Identical(v.typ, c.group.typ) {
			continue
		}
		if !started {
			src.Line("@st.BindWaitGroupHistory(&m,func(w *@worldSSA,id int)(string,int32){switch w.Actors[id].pc{")
			started = true
		}
		src.Line("case %d:return %q,w.Shared.%s", g.pc, v.field, v.field)
	}
	if started {
		src.Line("};return \"\",0})")
	}
}

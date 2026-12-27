package ssac

import (
	"go/token"
	"go/types"

	"golang.org/x/tools/go/ssa"
)

func scalarLocal(v ssa.Value) bool {
	a, ok := v.(*ssa.Alloc)
	return ok && scalar(a.Type().(*types.Pointer).Elem())
}

// Only direct calls may consume a known closure. Bind cells, not
// their current contents, so later stores are visible to every call.
func (p *expansion) closure(x *ssa.MakeClosure) {
	fn, ok := x.Fn.(*ssa.Function)
	if !ok || fn.Parent() != x.Parent() || p.end == 0 {
		fail(p.fn, x, "need a local actor closure")
	}
	for _, v := range x.Bindings {
		_, shared := p.captures[v]
		if !scalarLocal(v) && !shared && p.records[v] == nil {
			fail(p.fn, x, "unsupported closure cell")
		}
	}
	p.closures[x] = x
	p.elided[p.block]++
}

// Scalar cells use one private slot each. After expansion only direct
// loads and stores may refer to them. Published cells use the ordinary
// relocatable heap instead.
func (l *layout) checkLocals(b *body) {
	if len(l.locals) == 0 {
		return
	}
	for _, ins := range b.code {
		if v, ok := ins.(ssa.Value); ok && b.results[v] != nil {
			continue
		}
		for _, arg := range ins.Operands(nil) {
			if _, local := l.locals[*arg]; !local {
				continue
			}
			switch x := ins.(type) {
			case *ssa.UnOp:
				if x.Op == token.MUL {
					continue
				}
			case *ssa.Store:
				if x.Addr == *arg && scalar(x.Val.Type()) {
					continue
				}
			}
			fail(b.fn, ins, "escaping private scalar cell")
		}
	}
}

package typed

import (
	"fmt"
	"go/token"
	"go/types"
	"path/filepath"
	"strings"

	codegen "github.com/loov/schedtest/internal/compiler"
	"golang.org/x/tools/go/ssa"
)

func (c *compiler) literalChoice(x *ssa.Call) {
	view, stores := codegen.LiteralArgs(x.Call.Args[2], x)
	if len(stores) == 0 {
		return
	}
	names := make([]string, len(stores))
	for i, store := range stores {
		name, ok := literal(store.Val)
		if !ok {
			return
		}
		names[i] = name
	}
	c.options[x] = names
	codegen.OmitLiteral(view, stores, c.omit)
	if view.X.(*ssa.Alloc).Heap {
		for _, store := range stores {
			c.access(store, "write")
		}
	}
}

// A branch can select views of different lengths. Keep the incoming
// edge as an integer and reconstruct the view from the actor's current
// arrays. Only the matching choice result is known to index that view.
func (c *compiler) choiceView(p *ssa.Phi) bool {
	t, ok := p.Type().Underlying().(*types.Slice)
	if !ok || !textType(t.Elem()) || !c.actors[p.Parent()] || c.named == nil {
		return false
	}
	choice := func(x *ssa.Call) bool {
		fn := x.Call.StaticCallee()
		return fn != nil && fn.Object() == c.named && x.Call.Args[2] == p
	}
	for _, use := range *p.Referrers() {
		switch x := use.(type) {
		case *ssa.DebugRef:
		case *ssa.Call:
			if !choice(x) {
				return false
			}
		case *ssa.IndexAddr:
			call, ok := x.Index.(*ssa.Call)
			load, read := singleUser(x).(*ssa.UnOp)
			if !ok || !choice(call) || !read || load.Op != token.MUL {
				return false
			}
		default:
			return false
		}
	}
	var views []string
	n := 0
	for _, edge := range p.Edges {
		v := c.cells[edge]
		if v == nil || !v.local || !v.array || v.length != nil || len(v.members) == 0 || v.backing.selection != "" || v.backing.indexValue != nil {
			return false
		}
		n = max(n, len(v.members))
		views = append(views, fmt.Sprintf("%s[%d:%d]", v.backing.reference(), v.offset, v.offset+len(v.members)))
	}
	c.variable(p)
	v := &cell{local: true, typ: types.NewArray(t.Elem(), int64(n))}
	v.initArray(int64(n))
	v.selection = fmt.Sprintf("[...][]string{%s}[%s]", strings.Join(views, ","), c.vars[p])
	c.cells[p] = v
	return true
}

// A runtime choice takes its labels from the view at suspension. The
// backing can change while another actor is running.
func (c *compiler) choiceArray(x *ssa.Call) error {
	v := c.cells[x.Call.Args[2]]
	if v == nil || !v.array || v.length != nil || v.backing.indexValue != nil || len(v.members) == 0 || len(v.backing.members) > 64 || !textType(v.member(0).typ) {
		return at(x.Parent(), x.Pos(), "need a nonempty bounded choice table")
	}
	if c.choiceArrays == nil {
		c.choiceArrays = map[ssa.Instruction]*cell{}
	}
	c.choiceArrays[x] = v
	if _, ok := x.Call.Args[2].(*ssa.Phi); ok {
		c.dynamic[x] = x.Call.Args[2]
	}
	c.maxNames = max(c.maxNames, len(v.members))
	return nil
}

// The count belongs to this suspension. Resume consumes it even when
// the same instruction executes again with a different count.
func (c *compiler) saveChoices(ins ssa.Instruction, n ssa.Value) {
	pos := ins.Parent().Prog.Fset.Position(ins.Pos())
	site := fmt.Sprintf("%s:%d", filepath.Base(pos.Filename), pos.Line)
	if c.linked {
		c.line("s.choices=%s(%s,%q)", codegen.Fragment("@st.CheckChoiceCount"), c.expr(n), site)
	} else {
		c.line("s.choices=%s;if s.choices<1{panic(%q)}", c.expr(n), site+": invalid choice count")
	}
}

func (c *compiler) bindChoices(src *codegen.Source) {
	if len(c.options) == 0 && len(c.choiceArrays) == 0 {
		return
	}
	src.Line("@st.BindChoices(&m,func(w @worldSSA,id int)[]string{switch w.Actors[id].pc{")
	for _, g := range c.offers {
		if names := c.options[g.ins]; len(names) > 0 {
			src.Line("case %d:return %#v", g.pc, names)
		} else if c.choiceArrays[g.ins] != nil && c.dynamic[g.ins] != nil {
			src.Line("case %d:return w.Actors[id].names[:w.Actors[id].choices]", g.pc)
		} else if v := c.choiceArrays[g.ins]; v != nil {
			src.Line("case %d:return w.Actors[id].names[:%d]", g.pc, len(v.members))
		}
	}
	src.Line("};return nil})")
}

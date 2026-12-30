package typed

import (
	"fmt"
	"path/filepath"

	fixed "github.com/loov/schedtest/internal/compiler"
	"golang.org/x/tools/go/ssa"
)

func (c *compiler) literalChoice(x *ssa.Call) {
	view, stores := fixed.LiteralArgs(x.Call.Args[2], x)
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
	fixed.OmitLiteral(view, stores, c.omit)
	if view.X.(*ssa.Alloc).Heap {
		for _, store := range stores {
			c.access(store, "write")
		}
	}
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
	c.maxNames = max(c.maxNames, len(v.members))
	return nil
}

// The count belongs to this suspension. Resume consumes it even when
// the same instruction executes again with a different count.
func (c *compiler) saveChoices(ins ssa.Instruction, n ssa.Value) {
	pos := ins.Parent().Prog.Fset.Position(ins.Pos())
	site := fmt.Sprintf("%s:%d", filepath.Base(pos.Filename), pos.Line)
	if c.linked {
		c.line("s.choices=%s(%s,%q)", fixed.Fragment("@st.CheckChoiceCount"), c.expr(n), site)
	} else {
		c.line("s.choices=%s;if s.choices<1{panic(%q)}", c.expr(n), site+": invalid choice count")
	}
}

func (c *compiler) bindChoices(src *fixed.Source) {
	if len(c.options) == 0 && len(c.choiceArrays) == 0 {
		return
	}
	src.Line("@st.BindChoices(&m,func(w @worldSSA,id int)[]string{switch w.Actors[id].pc{")
	for _, g := range c.offers {
		if names := c.options[g.ins]; len(names) > 0 {
			src.Line("case %d:return %#v", g.pc, names)
		} else if v := c.choiceArrays[g.ins]; v != nil {
			src.Line("case %d:return w.Actors[id].names[:%d]", g.pc, len(v.members))
		}
	}
	src.Line("};return nil})")
}

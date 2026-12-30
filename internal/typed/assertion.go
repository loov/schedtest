package typed

import (
	"fmt"
	"strings"

	fixed "github.com/loov/schedtest/internal/compiler"
	"golang.org/x/tools/go/ssa"
)

type assertion struct {
	text   string
	format *ssa.Const
	args   []ssa.Value
}

// Remove the private variadic slice, retaining the scalar operands
// themselves. A later argument can suspend after earlier evaluations.
func (c *compiler) assertion(x *ssa.Call) error {
	args := x.Call.Args
	if !c.handles[args[0]] || c.observers[x.Parent()] {
		return at(x.Parent(), x.Pos(), "need an assertion by the current actor")
	}
	a := assertion{text: fixed.AssertionPrefix(x.Parent(), x.Pos())}
	if x.Call.StaticCallee().Object() == c.fatalf {
		format, ok := literal(args[1])
		if !ok || !fixed.SimpleFormat(format) {
			return at(x.Parent(), x.Pos(), "need a bounded assertion format")
		}
		a.format = args[1].(*ssa.Const)
	}
	last := args[len(args)-1]
	if k, ok := last.(*ssa.Const); !ok || !k.IsNil() {
		view, stores := fixed.LiteralArgs(last, x)
		if view == nil {
			return at(x.Parent(), x.Pos(), "need private assertion arguments")
		}
		fixed.OmitLiteral(view, stores, c.omit)
		size := 0
		for _, store := range stores {
			v := fixed.AssertionOperand(store)
			if v == nil || !scalar(v.Type()) {
				return at(x.Parent(), x.Pos(), "need scalar assertion operands")
			}
			if textType(v.Type()) {
				_, bound, ok := c.formats.Lookup(v)
				if text, isLiteral := literal(v); isLiteral {
					bound, ok = len(text), true
				}
				size += bound
				if !ok || size > 1<<20 {
					return at(x.Parent(), x.Pos(), "need bounded assertion text")
				}
			}
			c.omit[store.Val.(*ssa.MakeInterface)] = true
			a.args = append(a.args, v)
			if view.X.(*ssa.Alloc).Heap {
				c.access(store, "write")
			}
		}
	}
	if a.format == nil && len(a.args) == 1 {
		if text, ok := literal(a.args[0]); ok {
			a.text += text
			a.args = nil
		}
	}
	if len(a.args) > 0 || a.format != nil {
		c.prints = true
	}
	c.failures[x] = a
	return nil
}

func (c *compiler) emitAssertion(a assertion) {
	f := fault{text: a.text, assertion: true}
	if a.format == nil && len(a.args) == 0 {
		c.fail(f)
		return
	}
	c.textPayload = true
	f.printed = true
	var args []string
	for _, v := range a.args {
		args = append(args, fmt.Sprintf("%s(%s)", v.Type().Underlying(), c.expr(v)))
	}
	values := strings.Join(args, ",")
	pkg := c.world + "Fmt"
	if c.linked {
		pkg = fixed.Fragment("@fmt")
	}
	if len(c.deferred) == 0 {
		c.recordFault(f)
	}
	if a.format != nil {
		c.line("s.text=%s.Sprintf(%s,[]any{%s}...)", pkg, c.expr(a.format), values)
	} else {
		c.line("s.text=%s.Sprintln(%s);s.text=s.text[:len(s.text)-1]", pkg, values)
	}
	if len(c.deferred) > 0 {
		c.fail(f)
	} else {
		c.line("return")
	}
}

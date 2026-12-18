package compiler

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/token"
	"strings"
)

// channels reports whether the actor's world contains a modeled channel.
func (p *program) channels() bool {
	for _, v := range p.allocations {
		if v.channel {
			return true
		}
	}
	return false
}

// declareChannel emits a bounded channel and the operations on its copied
// buffer.
func (a allocation) declareChannel(b *bytes.Buffer) {
	method := strings.ToUpper(a.elem[:1]) + a.elem[1:]
	fmt.Fprintf(b, `
// %[1]s keeps the channel buffer and closed flag in the copied world.
type %[1]s struct{Data [%[2]d]%[3]s;N int;Closed bool}

// encode records the closed flag and buffered values in receive order.
func(v *%[1]s)encode(s *schedtest.State){
 s.Bool(v.Closed);s.Int(v.N)
 for i:=range v.N{s.%[4]s(v.Data[i])}
}

// send queues x after the scheduler has selected a ready send.
func(v *%[1]s)send(x %[3]s){
 if v.Closed{panic("send on closed channel")}
 v.Data[v.N]=x;v.N++
}

// receive removes the oldest value or returns zero for a drained channel.
func(v *%[1]s)receive()%[3]s{
 var zero %[3]s
 if v.N==0{return zero}
 x:=v.Data[0];v.N--
 copy(v.Data[:v.N],v.Data[1:v.N+1])
 v.Data[v.N]=zero
 return x
}

// close rejects further sends and leaves buffered values available.
func(v *%[1]s)close(){
 if v.Closed{panic("close of closed channel")}
 v.Closed=true
}
`, a.typ, a.size, a.elem, method)
}

// communication describes a channel case, its operands and the first
// instruction after it fires.
type communication struct {
	method, field string
	value         *operand
	next          int
}

// comm recognizes a single channel operation and binds its continuation.
func (p *program) comm(st ast.Stmt, next int) (communication, bool) {
	c := communication{next: next}
	var ch ast.Expr
	var target ast.Expr
	if st == nil {
		return c, true
	}
	switch x := st.(type) {
	case *ast.SendStmt:
		ch = x.Chan
		c.method = "send"
		c.value = p.expr(x.Value)
		// Go evaluates the value before the send blocks. Keep
		// only values we can safely read again when it resumes.
		if c.value.kind == shared || c.value.x != nil {
			p.fail(x.Value, "send a literal or a previously captured local")
		}
	case *ast.AssignStmt, *ast.ExprStmt:
		var e ast.Expr
		if a, ok := x.(*ast.AssignStmt); ok {
			if len(a.Lhs) != 1 || len(a.Rhs) != 1 || a.Tok != token.ASSIGN && a.Tok != token.DEFINE {
				return c, false
			}
			e = a.Rhs[0]
			target = a.Lhs[0]
		} else {
			e = x.(*ast.ExprStmt).X
		}
		switch t := ast.Unparen(e).(type) {
		case *ast.UnaryExpr:
			if t.Op != token.ARROW {
				return c, false
			}
			ch = t.X
			c.method = "receive"
			if target != nil {
				if _, ok := target.(*ast.Ident); !ok {
					p.fail(target, "receive into a variable")
				}
				c.value = p.expr(target)
			}
		case *ast.CallExpr:
			if !p.builtin(t, "close") {
				return c, false
			}
			ch = t.Args[0]
			c.method = "close"
		default:
			return c, false
		}
	default:
		return c, false
	}
	binding := p.identity(ch)
	if !strings.HasPrefix(binding, "w.") {
		p.fail(ch, "expected a shared buffered channel")
	}
	c.field = binding
	return c, true
}

// channelGate lowers a channel operation or a select and its case bodies into
// one scheduling point.
func (p *program) channelGate(st ast.Stmt, next, exit int) (instruction, bool) {
	i := instruction{site: p.position(st), variants: 1, next: -1}
	if selectStmt, ok := st.(*ast.SelectStmt); ok {
		i.label = `"select"`
		for _, n := range selectStmt.Body.List {
			clause := n.(*ast.CommClause)
			target := p.block(&ast.BlockStmt{List: clause.Body}, next, exit)
			c, ok := p.comm(clause.Comm, target)
			if !ok {
				p.fail(n, "unsupported select case")
			}
			if p.queued {
				for _, prev := range i.cases {
					if prev.field == c.field {
						p.fail(n, "queued select needs distinct channels")
					}
				}
			}
			i.cases = append(i.cases, c)
		}
		if len(i.cases) == 0 {
			p.fail(st, "empty select unsupported")
		}
		return i, true
	}
	c, ok := p.comm(st, next)
	if !ok {
		return i, false
	}
	i.cases = []communication{c}
	i.label = fmt.Sprintf("%q", c.method+" "+c.field[2:])
	return i, true
}

// ready returns the Go condition under which this case can proceed.
func (c communication) ready() string {
	switch c.method {
	case "send":
		return fmt.Sprintf("%[1]s.Closed||%[1]s.N<len(%[1]s.Data)", c.field)
	case "receive":
		return fmt.Sprintf("%[1]s.Closed||%[1]s.N>0", c.field)
	default:
		return "true"
	}
}

// writeOffers emits the count of enabled cases, counting default only when all
// others block.
func (i instruction) writeOffers(b *bytes.Buffer) {
	b.WriteString("n:=0\n")
	fallback := false
	for _, c := range i.cases {
		if c.field == "" {
			fallback = true
			continue
		}
		fmt.Fprintf(b, "if %s{n++}\n", c.ready())
	}
	if fallback {
		b.WriteString("if n==0{n=1}\n")
	}
	fmt.Fprintf(b, "return %s,n\n", i.label)
}

// writeSelection emits the chosen channel operation and branches to its
// continuation.
func (p *program) writeSelection(b *bytes.Buffer, i instruction) {
	fallback := -2
	for j, c := range i.cases {
		if c.field == "" {
			fallback = c.next
			continue
		}
		fmt.Fprintf(b, "if %s{if variant==0{\n", c.ready())
		switch c.method {
		case "send":
			fmt.Fprintf(b, "%s.send(%s)\n", c.field, c.value.render(p.frame))
		case "close":
			fmt.Fprintf(b, "%s.close()\n", c.field)
		case "receive":
			if c.value != nil {
				fmt.Fprintf(b, "%s=", c.value.render(p.frame))
			}
			fmt.Fprintf(b, "%s.receive()\n", c.field)
		}
		p.finishCase(b, c.next, i.cases[j+1:])
	}
	if fallback != -2 {
		fmt.Fprintf(b, "f.PC=%d\n", p.pc(fallback))
	} else {
		b.WriteString("panic(\"invalid selection\")\n")
	}
}

// finishCase sets the successor PC and accounts for any remaining non-default
// variants.
func (p *program) finishCase(b *bytes.Buffer, next int, rest []communication) {
	fmt.Fprintf(b, "f.PC=%d;break}\n", p.pc(next))
	// Only a later communication can consume another variant. Skip default.
	for _, c := range rest {
		if c.field != "" {
			b.WriteString("variant--\n")
			break
		}
	}
	b.WriteString("}\n")
}

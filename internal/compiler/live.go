package compiler

import (
	"bytes"
	"fmt"
	"slices"
)

// gate reports whether the scheduler can suspend the actor at this
// instruction.
func (i instruction) gate() bool {
	return i.variants > 0 || i.acquire || i.wait || i.method == "Signal"
}

// liveness propagates reads backward to separate saved locals from step-local
// temporaries.
func (p *program) liveness() {
	for pc := range p.code {
		p.code[pc].analyze()
	}
	// Propagate backwards to a fixed point, including loop back edges.
	for changed := true; changed; {
		changed = false
		for _, i := range p.code {
			merge := func(pc int, defs []string) {
				if pc < 0 {
					return
				}
				for name := range p.code[pc].live {
					if !slices.Contains(defs, name) && !i.live[name] {
						i.live[name] = true
						changed = true
					}
				}
			}
			merge(i.next, i.defs)
			for _, c := range i.cases {
				var defs []string
				if c.method == "receive" && c.value != nil && c.value.kind == private {
					defs = []string{c.value.name}
				}
				merge(c.next, defs)
			}
			if i.condition != nil {
				merge(i.other, i.defs)
			}
		}
	}
	keep := map[string]bool{}
	for _, i := range p.code {
		if i.gate() {
			for n := range i.live {
				keep[n] = true
			}
		}
	}
	// Case operands render with the frame set: a receive target need not be
	// live at its own gate.
	p.frame = keep
	locals := p.locals
	p.locals = nil
	for _, v := range locals {
		if keep[v.name] {
			p.locals = append(p.locals, v)
		} else {
			p.temps = append(p.temps, v)
		}
	}
	for j, v := range p.fields {
		if p.tracked(j) {
			if p.indices == nil {
				p.indices = make(map[string]int)
			}
			p.indices[v.name] = j
		}
	}
	for pc := range p.code {
		i := &p.code[pc]
		i.render(keep)
		if j, ok := p.indices[i.write]; ok {
			i.stmt = fmt.Sprintf("j.Touch(%d,int(%s));%s", j, i.target.y.render(keep), i.stmt)
		}
	}
}

// writeTemps declares the locals whose lifetimes fit inside one step.
func (p *program) writeTemps(b *bytes.Buffer) {
	if len(p.temps) == 0 {
		return
	}
	b.WriteString("var t struct{\n")
	for _, v := range p.temps {
		fmt.Fprintf(b, "%s %s\n", v.name, v.typ)
	}
	b.WriteString("}\n")
}

// clearDead emits zero assignments so unused frame values cannot distinguish
// equal states.
func (p *program) clearDead(b *bytes.Buffer, i instruction) {
	for _, v := range p.locals {
		if !i.live[v.name] {
			zero := "0"
			switch p.values[v.typ].Underlying().String() {
			case "bool":
				zero = "false"
			case "string":
				zero = `""`
			}
			fmt.Fprintf(b, "f.%s=%s\n", v.name, zero)
		}
	}
}

package compiler

import (
	"bytes"
	"fmt"
	"go/scanner"
	"go/token"
	"strings"
)

func (i instruction) gate() bool {
	return i.variants > 0 || i.acquire || i.wait || i.method == "Signal"
}

// Lowering spells every variable as f.local or w.field. Scan those
// selectors once, skipping literals (including text like "f.V0_x").
func selectors(text string, visit func(int, string, string)) {
	var s scanner.Scanner
	file := token.NewFileSet().AddFile("", -1, len(text))
	s.Init(file, []byte(text), nil, 0)
	for {
		pos, tok, id := s.Scan()
		if tok == token.EOF {
			return
		}
		if tok == token.IDENT && (id == "w" || id == "f") {
			if _, t, _ := s.Scan(); t == token.PERIOD {
				_, _, field := s.Scan()
				visit(file.Offset(pos), id, field)
			}
		}
	}
}

func (i *instruction) analyze() {
	i.live = map[string]bool{}
	selectors(i.stmt+i.condition, func(off int, recv, name string) {
		prefix := recv + "." + name
		lhs := off == 0 && strings.HasPrefix(i.stmt, prefix) && i.method == ""
		kill := lhs && strings.HasPrefix(i.stmt[len(prefix):], " = ")
		if recv == "w" {
			if lhs {
				i.write = name
			}
			if !kill {
				i.reads = append(i.reads, name)
			}
		} else if kill {
			i.def = name
		} else {
			i.live[name] = true
		}
	})
}

func (p *program) liveness() {
	for pc := range p.code {
		p.code[pc].analyze()
	}
	// Propagate backwards to a fixed point, including loop back edges.
	for changed := true; changed; {
		changed = false
		for _, i := range p.code {
			merge := func(pc int) {
				if pc < 0 {
					return
				}
				for name := range p.code[pc].live {
					if name != i.def && !i.live[name] {
						i.live[name] = true
						changed = true
					}
				}
			}
			merge(i.next)
			if i.condition != "" {
				merge(i.other)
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
	locals := p.locals
	p.locals = nil
	for _, v := range locals {
		if keep[v.name] {
			p.locals = append(p.locals, v)
		} else {
			p.temps = append(p.temps, v)
		}
	}
	if len(p.temps) == 0 {
		return
	}
	rename := func(text string) string {
		data := []byte(text)
		selectors(text, func(off int, recv, name string) {
			if recv == "f" && !keep[name] {
				data[off] = 't'
			}
		})
		return string(data)
	}
	for pc := range p.code {
		i := &p.code[pc]
		i.stmt = rename(i.stmt)
		i.condition = rename(i.condition)
	}
}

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

func (p *program) clearDead(b *bytes.Buffer, i instruction) {
	for _, v := range p.locals {
		if !i.live[v.name] {
			fmt.Fprintf(b, "f.%s=%s\n", v.name, map[string]string{"int": "0", "bool": "false", "string": `""`}[v.typ])
		}
	}
}

package model

import (
	"fmt"
	"go/ast"
	"go/types"
	"os"
	"strconv"
	"strings"

	"github.com/loov/schedtest/internal/scheduler"
	"golang.org/x/tools/go/ssa"
)

// Debug references describe source variables without making their
// operands live. A register may have several names after SSA folding.
func (f *function) sourceNames() {
	f.names = make([]string, len(f.slots))
	for value, slot := range f.slots {
		switch value.(type) {
		case *ssa.Parameter, *ssa.FreeVar:
			f.names[slot] = value.Name()
		}
	}
	for _, ins := range f.code {
		if d, ok := ins.(*ssa.DebugRef); ok {
			id, named := d.Expr.(*ast.Ident)
			slot, found := f.slots[d.X]
			if named && found && f.names[slot] == "" {
				f.names[slot] = id.Name
			}
		}
	}
}

func (p *program) display(t types.Type, x word) string {
	if b, ok := t.Underlying().(*types.Basic); ok {
		switch {
		case b.Info()&types.IsString != 0:
			return strconv.Quote(p.text[x])
		case b.Info()&types.IsBoolean != 0:
			return strconv.FormatBool(x != 0)
		case b.Info()&types.IsUnsigned != 0:
			return strconv.FormatUint(uint64(x), 10)
		}
	}
	return strconv.FormatInt(x, 10)
}

// Source text is needed only for a replay. A moved or missing file
// should leave the location and live values usable.
func (p *program) source(f *frame) string {
	pos := f.position()
	if p.sources == nil {
		p.sources = map[string][]string{}
	}
	lines, ok := p.sources[pos.Filename]
	if !ok {
		data, _ := os.ReadFile(pos.Filename)
		lines = strings.Split(string(data), "\n")
		p.sources[pos.Filename] = lines
	}
	if pos.Line <= 0 || pos.Line > len(lines) {
		return ""
	}
	return strings.TrimSpace(lines[pos.Line-1])
}

func (s *image) stack(t *thread) string {
	if t.frameID != 0 {
		live := t.clone()
		t = &live
	}
	var b strings.Builder
	for i := len(t.frames) - 1; i >= 0; i-- {
		f := t.frames[i]
		if b.Len() > 0 {
			b.WriteString(" ← ")
		}
		b.WriteString(f.site())
		for j, name := range f.names {
			if name == "" || f.live[f.pc][j/64]&(1<<(j%64)) == 0 {
				continue
			}
			typ, x := f.types[j], f.regs[j]
			if ptr, ok := typ.Underlying().(*types.Pointer); ok && x >= stackBase && x-stackBase < word(len(t.stack)) {
				typ, x = ptr.Elem(), t.stack[x-stackBase]
			}
			if _, ok := typ.Underlying().(*types.Basic); ok {
				fmt.Fprintf(&b, " %s=%s", name, s.display(typ, x))
			}
		}
		if line := s.source(&f); line != "" {
			fmt.Fprintf(&b, "  %s", line)
		}
	}
	return b.String()
}

func field(t types.Type, offset word) (string, types.Type) {
	if width(t) == 1 {
		return "", t
	}
	switch u := t.Underlying().(type) {
	case *types.Struct:
		for f := range u.Fields() {
			size := width(f.Type())
			if offset < size {
				suffix, elem := field(f.Type(), offset)
				return "." + f.Name() + suffix, elem
			}
			offset -= size
		}
	case *types.Array:
		n := width(u.Elem())
		suffix, elem := field(u.Elem(), offset%n)
		return fmt.Sprintf("[%d]%s", offset/n, suffix), elem
	}
	return "", t
}

// Report differences only during diagnostic replay. Setup addresses
// are stable. Dynamically allocated objects can move between steps.
func (p *program) changes(before, after State) []scheduler.Change {
	p.mu.Lock()
	defer p.mu.Unlock()
	a, b := p.images[before], p.images[after]
	var diff []scheduler.Change
	if a.now != b.now {
		diff = append(diff, scheduler.Change{Field: "clock", Before: fmt.Sprint(a.now), After: fmt.Sprint(b.now)})
	}
	for _, obj := range a.objects[:p.fixed] {
		for i := range obj.size {
			addr := obj.base + i
			x, y := a.load(addr), b.load(addr)
			if x == y {
				continue
			}
			name := p.labels[obj.base]
			if name == "" {
				name = fmt.Sprintf("heap[%d]", obj.base)
			}
			n := width(obj.elem)
			if obj.size > n {
				name += fmt.Sprintf("[%d]", i/n)
			}
			suffix, t := field(obj.elem, i%n)
			diff = append(diff, scheduler.Change{Field: name + suffix, Before: p.display(t, x), After: p.display(t, y)})
		}
	}
	return diff
}

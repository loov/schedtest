package schedtest

import (
	"cmp"
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/loov/schedtest/internal/gosource"
	"golang.org/x/tools/go/ssa"
)

// sourceNames associates debug references with registers without extending
// their lifetimes. SSA folding can give one register several names.
func (f *functionLayout) sourceNames() {
	f.names = make([]string, len(f.slots))
	for value, slot := range f.slots {
		switch value.(type) {
		case *ssa.Parameter, *ssa.FreeVar:
			f.names[slot] = value.Name()
		}
	}
	for _, block := range f.fn.Blocks {
		for _, ins := range block.Instrs {
			d, ok := ins.(*ssa.DebugRef)
			if !ok {
				continue
			}
			id, named := d.Expr.(*ast.Ident)
			slot, found := f.slots[d.X]
			if named && found && f.names[slot] == "" {
				f.names[slot] = id.Name
			}
		}
	}
}

// display formats a register word using its Go type.
func (p *program) display(t types.Type, x int64) string {
	if b, ok := t.Underlying().(*types.Basic); ok {
		switch {
		case b.Info()&types.IsString != 0:
			return strconv.Quote(p.text[x])
		case b.Info()&types.IsBoolean != 0:
			return strconv.FormatBool(x != 0)
		case floating(t):
			return fmt.Sprint(p.formatArg(t, x))
		case b.Info()&types.IsUnsigned != 0:
			return strconv.FormatUint(uint64(x), 10)
		}
	}
	if isSpecial(t, "time", "Time") {
		if x < timeSplit {
			return fmt.Sprintf("zero%+d", x)
		}
		if x > lastTime {
			return strconv.FormatUint(p.instant(x)-timeEpoch, 10)
		}
		x -= timeEpoch
	}
	return strconv.FormatInt(x, 10)
}

// source reads a replay site's source line when the file is still available.
func (p *program) source(f *frame) string {
	return p.sourceAt(f.position())
}

func (p *program) sourceAt(pos token.Position) string {
	if p.sources == nil {
		p.sources = map[string][]string{}
	}
	lines, ok := p.overlay[pos.Filename]
	if !ok {
		lines, ok = p.sources[pos.Filename]
	}
	if !ok {
		data, _ := gosource.Build{}.ReadFile(pos.Filename)
		lines = strings.Split(string(data), "\n")
		p.sources[pos.Filename] = lines
	}
	if pos.Line <= 0 || pos.Line > len(lines) {
		return ""
	}
	return strings.TrimSpace(lines[pos.Line-1])
}

// stack renders the actor's call sites and live values for a failure report.
func (s *image) stack(t *thread) string {
	if t.frameID != 0 {
		live := t.clone()
		t = &live
	}
	var b strings.Builder
	for _, f := range slices.Backward(t.frames) {
		if b.Len() > 0 {
			b.WriteString(" ← ")
		}
		b.WriteString(f.site())
		for j, name := range f.names {
			if name == "" || f.live[f.pc][j/64]&(1<<(j%64)) == 0 {
				continue
			}
			typ, x := f.types[j], f.regs[j]
			if ptr, ok := typ.Underlying().(*types.Pointer); ok && x >= stackBase && x-stackBase < int64(len(t.stack)) {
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

// opaqueLayout tells diagnostics and reference comparison when the
// model word must not be interpreted as the fields of the Go type.
// Also keep library internals such as the fields of time.Timer hidden.
func opaqueLayout(t types.Type) (traceKind, bool) {
	if k, ok := specialKind(t); ok {
		return k, true
	}
	_, basic := t.Underlying().(*types.Basic)
	return traceUnderlying, !basic && special(t) != ""
}

// fieldAt resolves a word offset to a field or array path and its element
// type.
func fieldAt(t types.Type, offset int64) (string, types.Type) {
	// The model gives library types such as sync.Mutex one opaque word.
	if _, ok := opaqueLayout(t); ok {
		return "", t
	}
	switch u := t.Underlying().(type) {
	case *types.Struct:
		for f := range u.Fields() {
			size := width(f.Type())
			if offset < size {
				suffix, elem := fieldAt(f.Type(), offset)
				return "." + f.Name() + suffix, elem
			}
			offset -= size
		}
	case *types.Array:
		n := width(u.Elem())
		suffix, elem := fieldAt(u.Elem(), offset%n)
		return fmt.Sprintf("[%d]%s", offset/n, suffix), elem
	}
	return "", t
}

// distinguishLabels keeps loop captures and repeated allocations separate
// in reports keyed by field path. Reserve the clock and heap[n] paths.
func (p *program) distinguishLabels() {
	counts := map[string]int{"clock": 1, "heap": 1}
	for _, name := range p.labels {
		counts[name]++
	}
	for addr, name := range p.labels {
		if name != "" && counts[name] > 1 {
			p.labels[addr] = fmt.Sprintf("%s#%d", name, addr)
		}
	}
}

// word names the word at offset off in obj by its setup label, element and
// field path, and returns the word's type.
func (s *image) word(obj object, off int64) (string, types.Type) {
	name := s.labels[obj.base]
	if name == "" {
		name = fmt.Sprintf("heap[%d]", obj.base)
	}
	n := width(obj.elem)
	if obj.size > n {
		name += fmt.Sprintf("[%d]", off/n)
	}
	suffix, t := fieldAt(obj.elem, off%n)
	return name + suffix, t
}

// onlyMoved reports whether the setup word at addr can differ between two
// states only because the collector moved objects. A step that replaces one
// allocated object with another looks the same, so changes leaves it out and
// history reads all writes from the replay log instead.
func (p *program) onlyMoved(addr, x, y int64) bool {
	i, ok := slices.BinarySearchFunc(p.roots, addr, func(r rootCell, addr int64) int { return cmp.Compare(r.addr, addr) })
	if !ok {
		return false
	}
	g := (&image{program: p}).visiting(func(addr, _ int64) int64 {
		if addr < stackBase {
			return min(addr, p.fixedEnd)
		}
		return addr
	})
	r := p.roots[i]
	return g.word(r.kind, r.typ, x) == g.word(r.kind, r.typ, y)
}

// recordedChanges reports the entire step in allocation order. Mixing
// addresses from the compacted snapshots with those in the log would
// rename a live object between two consecutive writes.
func (s *image) recordedChanges(e *Event, before int64) {
	if e.Changes != nil {
		return
	} // The caller supplied its own changes.
	if before != s.now {
		e.Changes = append(e.Changes, Change{Field: "clock", Before: fmt.Sprint(before), After: fmt.Sprint(s.now)})
	}
	for _, addr := range slices.Sorted(maps.Keys(s.log.old)) {
		x, y := s.log.old[addr], s.load(addr)
		if addr >= s.fixedEnd || x == y || len(s.scratchWords) > 0 && s.scratchWords[addr] != 0 {
			continue
		}
		obj := s.objectAt(addr)
		if obj == nil {
			continue // the list of contexts
		}
		name, t := s.word(*obj, addr-obj.base)
		e.Changes = append(e.Changes, Change{Field: name, Before: s.display(t, x), After: s.display(t, y)})
	}
}

// changes compares setup objects during diagnostic replay. Their addresses
// stay fixed while later allocations can move between steps.
func (p *program) changes(before, after ModelState) []Change {
	p.mu.Lock()
	defer p.mu.Unlock()
	a, b := p.view(before), p.view(after)
	var diff []Change
	if a.now != b.now {
		diff = append(diff, Change{Field: "clock", Before: fmt.Sprint(a.now), After: fmt.Sprint(b.now)})
	}
	for _, obj := range p.fixed {
		for i := range obj.size {
			addr := obj.base + i
			x, y := a.load(addr), b.load(addr)
			if x == y || p.onlyMoved(addr, x, y) {
				continue
			}
			name, t := a.word(obj, i)
			diff = append(diff, Change{Field: name, Before: p.display(t, x), After: p.display(t, y)})
		}
	}
	return diff
}

package schedtest

import (
	"cmp"
	"maps"
	"path/filepath"
	"slices"

	"github.com/loov/schedtest/internal/ssac"
	"golang.org/x/tools/go/ssa"
)

// Each source file has two spellings in runtime.Func.FileLine. Keep
// the import path for diagnostics, even in a build without -trimpath.
type sourceFile struct {
	path, absolute string
}

// A line directive changes the address reported by runtime.Func, but
// the offset used to bind a managed frame belongs to the physical file.
// Distinct declarations on one logical line still share an index key.
type setupAddress struct {
	reported, physical sourceFile
	line               int
}

func setupPosition(importPath string, fn *ssa.Function) setupAddress {
	pos := fn.Prog.Fset.Position(fn.Pos())
	physical := fn.Prog.Fset.PositionFor(fn.Pos(), false)
	source := sourceFile{filepath.Join(importPath, filepath.Base(physical.Filename)), physical.Filename}
	abs := filepath.Clean(pos.Filename)
	if pos.Filename == "" {
		// A line directive without a filename reports ?? in runtime.Func.
		abs = "??"
	}
	trim := abs
	if rel, err := filepath.Rel(filepath.Dir(physical.Filename), abs); err == nil && filepath.IsLocal(rel) {
		trim = filepath.Join(importPath, rel)
	}
	return setupAddress{sourceFile{trim, abs}, source, pos.Line}
}

type selection struct {
	variant         string
	literal, shared bool
}

type setupEntry struct {
	selection
	expr string
}

type setupIndex map[sourceFile]map[int][]setupEntry

func (index setupIndex) add(addr setupAddress, key selection, expr string) {
	file, line := addr.reported, addr.line
	if file != addr.physical {
		expr = ssac.Fragment("%s.From(file,%q,%q)", expr, addr.physical.path, addr.physical.absolute)
	}
	lines := index[file]
	if lines == nil {
		lines = make(map[int][]setupEntry)
		index[file] = lines
	}
	for i, entry := range lines[line] {
		if entry.selection == key {
			lines[line][i].expr = ssac.Fragment(`@st.Rejected("put each scenario on its own line",false)`)
			return
		}
	}
	lines[line] = append(lines[line], setupEntry{key, expr})
}

func (l setupLayout) managedExpr() string {
	return ssac.Fragment("@st.Managed(%d,%d,%t)", l.offset, l.inputs, l.linear)
}

// Resolve a source address directly in generated Go. The lookup is cold
// and runs once per Compile, never when taking a step or resuming a frame.
func (index setupIndex) source() ssac.Source {
	var src ssac.Source
	src.Line("func init(){@st.LinkSetups(func(file string,line int,variant string,literal,shared bool)(@st.Binding,string){switch file{")
	for _, f := range slices.SortedFunc(maps.Keys(index), func(a, b sourceFile) int {
		return cmp.Or(cmp.Compare(a.path, b.path), cmp.Compare(a.absolute, b.absolute))
	}) {
		if f.path == f.absolute {
			src.Line("case %q: switch line {", f.path)
		} else {
			src.Line("case %q,%q: switch line {", f.path, f.absolute)
		}
		lines := index[f]
		for _, line := range slices.Sorted(maps.Keys(lines)) {
			src.Line("case %d:", line)
			for _, entry := range lines[line] {
				src.Line("if literal==%t && shared==%t && variant==%q {return %s,%q}", entry.literal, entry.shared, entry.variant, entry.expr, f.path)
			}
		}
		src.Line("}")
	}
	src.Line("};return @st.Binding{},\"\"})}")
	return src
}

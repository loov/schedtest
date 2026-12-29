package schedtest

import (
	"bytes"
	"cmp"
	"fmt"
	"maps"
	"path/filepath"
	"slices"

	"golang.org/x/tools/go/ssa"
)

// Each source file has two spellings in runtime.Func.FileLine. Keep
// the import path for diagnostics, even in a build without -trimpath.
type sourceFile struct {
	path, absolute string
}

// Line directives can point at two different files with the same base
// name. Preserve the directory in the trimmed spelling as Go does.
func setupPosition(importPath string, fn *ssa.Function) (sourceFile, int) {
	pos := fn.Prog.Fset.Position(fn.Pos())
	physical := fn.Prog.Fset.PositionFor(fn.Pos(), false)
	abs := filepath.Clean(pos.Filename)
	rel, err := filepath.Rel(filepath.Dir(physical.Filename), abs)
	if err != nil || !filepath.IsLocal(rel) {
		return sourceFile{abs, abs}, pos.Line
	}
	return sourceFile{filepath.Join(importPath, rel), abs}, pos.Line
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

func (index setupIndex) add(file sourceFile, line int, key selection, expr string) {
	lines := index[file]
	if lines == nil {
		lines = make(map[int][]setupEntry)
		index[file] = lines
	}
	for i, entry := range lines[line] {
		if entry.selection == key {
			lines[line][i].expr = `st.Rejected("put each scenario on its own line",false)`
			return
		}
	}
	lines[line] = append(lines[line], setupEntry{key, expr})
}

func managedExpr(offset, inputs int, linear bool) string {
	return fmt.Sprintf("st.Managed(%d,%d,%t)", offset, inputs, linear)
}

// Resolve a source address directly in generated Go. The lookup is cold
// and runs once per Compile, never when taking a step or resuming a frame.
func (index setupIndex) source() []byte {
	var src bytes.Buffer
	fmt.Fprintln(&src, "func init(){st.LinkSetups(func(file string,line int,variant string,literal,shared bool)(st.Binding,string){switch file{")
	for _, f := range slices.SortedFunc(maps.Keys(index), func(a, b sourceFile) int {
		return cmp.Or(cmp.Compare(a.path, b.path), cmp.Compare(a.absolute, b.absolute))
	}) {
		fmt.Fprintf(&src, "case %q", f.path)
		if f.path != f.absolute {
			fmt.Fprintf(&src, ",%q", f.absolute)
		}
		fmt.Fprintln(&src, ": switch line {")
		lines := index[f]
		for _, line := range slices.Sorted(maps.Keys(lines)) {
			fmt.Fprintf(&src, "case %d:\n", line)
			for _, entry := range lines[line] {
				fmt.Fprintf(&src, "if literal==%t && shared==%t && variant==%q {return %s,%q}\n", entry.literal, entry.shared, entry.variant, entry.expr, f.path)
			}
		}
		fmt.Fprintln(&src, "}")
	}
	fmt.Fprintln(&src, "};return st.Binding{},\"\"})}")
	return src.Bytes()
}

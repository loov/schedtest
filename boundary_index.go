package schedtest

import (
	"maps"
	"path/filepath"
	"slices"

	"github.com/loov/schedtest/internal/gosource"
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
	literal, shared bool
	expr, path      string
}

// Group by the exact file and line reported by runtime.Func. A directive
// in another package can claim only one of a file's two spellings.
type setupIndex map[string]*setupFile

type setupFile struct {
	alias             string // other spelling, empty if this name has multiple owners
	trimmed, absolute setupLines
}

type setupLines map[int]map[string][]setupEntry

func (index setupIndex) spelling(name, alias string) *setupFile {
	f := index[name]
	if f == nil {
		f = &setupFile{alias: alias}
		index[name] = f
	} else if f.alias != alias {
		f.alias = ""
	}
	return f
}

func (index setupIndex) add(addr setupAddress, key selection, expr string) {
	file := addr.reported
	if file != addr.physical {
		expr = ssac.Fragment("%s.From(file,%q,%q)", expr, addr.physical.path, addr.physical.absolute)
	}
	entry := setupEntry{key.literal, key.shared, expr, file.path}
	index.spelling(file.path, file.absolute).trimmed.insert(addr.line, key.variant, entry)
	index.spelling(file.absolute, file.path).absolute.insert(addr.line, key.variant, entry)
}

func (lines *setupLines) insert(line int, variant string, entry setupEntry) {
	if *lines == nil {
		*lines = make(setupLines)
	}
	variants := (*lines)[line]
	if variants == nil {
		variants = make(map[string][]setupEntry)
		(*lines)[line] = variants
	}
	// At most four forms of a single variant can occupy this line.
	entries := variants[variant]
	for i, old := range entries {
		if old.literal == entry.literal && old.shared == entry.shared {
			entries[i].expr = ssac.Fragment(`@st.Rejected("put each scenario on its own line",%s)`, gosource.Bool(false))
			return
		}
	}
	variants[variant] = append(entries, entry)
}

func (l setupLayout) managedExpr() string {
	return ssac.Fragment("@st.Managed(%d,%d,%s)", l.offset, l.inputs, gosource.Bool(l.linear))
}

// Resolve a source address directly in generated Go. The lookup is cold
// and runs once per Compile, never when taking a step or resuming a frame.
func (index setupIndex) source() ssac.Source {
	var src ssac.Source
	src.Line("func init(){@st.LinkSetups(func(file @st.LookupName,line @st.LookupLine,variant @st.LookupName,literal,shared @st.LookupFlag)(@st.Binding,@st.LookupName){switch file{")
	for _, name := range slices.Sorted(maps.Keys(index)) {
		f := index[name]
		// Share a switch body only when both spellings agree.
		if other := f.alias; other != "" && other != name && index[other].alias == name {
			if f.trimmed == nil {
				continue
			}
			src.Line("case %q,%q:", name, other)
			f.trimmed.emit(&src)
			continue
		}
		src.Line("case %q:", name)
		if f.alias == name {
			f.trimmed.emit(&src)
			continue
		}
		// In trimmed builds a path outside the declaring package
		// stays absolute. It can coincide with a local setup only
		// when the local setup has an absolute name too.
		src.Line("if @st.TrimmedPaths() {")
		f.trimmed.emit(&src)
		src.Line("} else {")
		f.absolute.emit(&src)
		src.Line("}")
	}
	src.Line(`};return @st.Binding{},""})}`)
	return src
}

func (lines setupLines) emit(src *ssac.Source) {
	src.Line("switch line {")
	for _, line := range slices.Sorted(maps.Keys(lines)) {
		src.Line("case %d: switch variant {", line)
		variants := lines[line]
		for _, variant := range slices.Sorted(maps.Keys(variants)) {
			src.Line("case %q:", variant)
			for _, entry := range variants[variant] {
				src.Line("if literal==(%s) && shared==(%s) {return %s,%q}", gosource.Bool(entry.literal), gosource.Bool(entry.shared), entry.expr, entry.path)
			}
		}
		src.Line("}")
	}
	src.Line("}")
}

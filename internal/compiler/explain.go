package compiler

import (
	"fmt"
	"go/ast"
	"go/types"
	"strings"
)

// Explain checks the input in memory and reports unsupported fields and
// native scheduling points. It writes no files.
func (o Options) Explain(in, out string) (string, error) {
	files, dir, err := load(in, out, o.Tests)
	if err != nil {
		return "", err
	}
	// Without an output file the previous output stays in the input. The
	// final check drops a generated file that declares the same names as
	// the new code and keeps the others, such as native wrappers.
	var report strings.Builder
	o.report = &report
	o.output = out
	code, err := o.build(files, dir)
	if err != nil {
		return report.String(), err
	}
	fmt.Fprintf(&report, "Checked %d source files. Generated %d bytes in memory.\n", len(files), len(code))
	return report.String(), nil
}

// describe reports the state and actor declarations the compiler recognizes in
// file.
func (s *source) describe(file *ast.File) {
	for _, decl := range file.Decls {
		switch d := decl.(type) {
		case *ast.GenDecl:
			for _, spec := range d.Specs {
				ts, ok := spec.(*ast.TypeSpec)
				if !ok {
					continue
				}
				if s.Native != "" && ts.Name.Name != s.Native {
					continue
				}
				obj := s.info.Defs[ts.Name]
				if obj == nil {
					continue
				}
				st, ok := obj.Type().Underlying().(*types.Struct)
				if !ok {
					continue
				}
				for f := range st.Fields() {
					typ := f.Type().String()
					if primitiveType[typ] != "" || typ == "sync.Cond" || typ == "sync.Mutex" {
						continue
					}
					if f.Embedded() || f.Name() == "_" || !sharedType(f.Type()) {
						fmt.Fprintf(s.report, "%s: %s.%s (%s) needs a value representation for copied search\n", s.fs.Position(f.Pos()), ts.Name.Name, f.Name(), typ)
					}
				}
			}
		case *ast.FuncDecl:
			for _, tag := range []string{"actor", "scenario", "atomic"} {
				if marked(d.Doc, tag) {
					fmt.Fprintf(s.report, "%s: %s %s\n", s.position(d), tag, d.Name)
				}
			}
		}
	}
}

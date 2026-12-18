package compiler

import (
	"bytes"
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
	// Without an output file, drop generated files so scenario mode can
	// regenerate them. Native wrappers and state encoders leave scenario
	// helpers out, so keep the other generated files for them.
	if out == "" && o.Native == "" && o.State == "" {
		inputs := files[:0]
		for _, f := range files {
			if !bytes.HasPrefix(f.data, []byte(header)) {
				inputs = append(inputs, f)
			}
		}
		files = inputs
	}
	if len(files) == 0 {
		return "", fmt.Errorf("schedgen: no input declarations")
	}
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

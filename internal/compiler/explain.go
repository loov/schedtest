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
	worlds := s.worlds(file)
	for _, decl := range file.Decls {
		switch d := decl.(type) {
		case *ast.GenDecl:
			for _, spec := range d.Specs {
				ts, ok := spec.(*ast.TypeSpec)
				if !ok {
					continue
				}
				if !worlds[ts.Name.Name] && !marked(d.Doc, "state") && !marked(ts.Doc, "state") {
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

// worlds names the local types the options and directives select as shared
// state, so the report leaves out types no actor uses.
func (s *source) worlds(file *ast.File) map[string]bool {
	names := map[string]bool{}
	if s.Native != "" {
		names[s.Native] = true
		return names
	}
	for name := range strings.SplitSeq(s.State, ",") {
		names[strings.TrimSpace(name)] = true
	}
	local := func(e ast.Expr) {
		if star, ok := e.(*ast.StarExpr); ok {
			e = star.X
		}
		if id, ok := e.(*ast.Ident); ok {
			names[id.Name] = true
		}
	}
	for _, decl := range file.Decls {
		if fn, ok := decl.(*ast.FuncDecl); ok && marked(fn.Doc, "actor") {
			if fn.Recv != nil {
				local(fn.Recv.List[0].Type)
			}
			for _, p := range fn.Type.Params.List {
				local(p.Type)
			}
		}
	}
	for _, doc := range file.Comments {
		for _, c := range doc.List {
			if args, ok := strings.CutPrefix(c.Text, "//schedtest:scenario "); ok {
				for _, arg := range strings.Fields(args) {
					if typ, _, ok := strings.Cut(arg, "."); ok {
						names[typ] = true
					}
				}
			}
		}
	}
	return names
}

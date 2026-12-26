package compiler

import (
	"fmt"
	"go/ast"
	"go/types"
	"os"
	"path/filepath"
	"strings"

	"github.com/loov/schedtest/internal/gosource"
)

// Explain checks the input in memory and reports unsupported fields and
// native scheduling points. It writes no files. With out it reads the same
// files that Generate would. An empty out means the plans that the test
// overlay stages, which replace DefaultOutput beside the input or go beside
// the helpers in it.
func (o Options) Explain(in, out string) (string, error) {
	overlay := out == ""
	if overlay {
		out = DefaultOutput
		if info, err := os.Stat(in); err == nil && info.IsDir() {
			out = filepath.Join(in, out)
		} else {
			out = filepath.Join(filepath.Dir(in), out)
		}
	}
	report := new(strings.Builder)
	o.report = report
	code, files, err := o.generate(in, out)
	if err != nil && overlay {
		kept := new(strings.Builder)
		o.report = kept
		if again, n, keepErr := o.keepHelpers(in, out); keepErr == nil {
			report, code, files, err = kept, again, n, nil
		}
	}
	if err != nil {
		return report.String(), err
	}
	fmt.Fprintf(report, "Checked %d source files. Generated %d bytes in memory.\n", files, len(code))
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
				var onces map[string]onceFunc
				if s.Native == "" && s.State == "" && worlds[ts.Name.Name] {
					onces = s.bindOnces(st)
				}
				for f := range st.Fields() {
					typ := syncType(f.Type())
					if primitiveType[typ] != "" || typ == "sync.Cond" || typ == "sync.Mutex" || onces[f.Name()].fn != nil {
						continue
					}
					if f.Embedded() || f.Name() == "_" || !sharedType(f.Type()) {
						fmt.Fprintf(s.report, "%s: %s.%s (%s) needs a value representation for copied search\n", s.fs.Position(f.Pos()), ts.Name.Name, f.Name(), types.TypeString(types.Unalias(f.Type()), types.RelativeTo(s.pkg)))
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
	for _, name := range s.states {
		names[name] = true
	}
	local := func(e ast.Expr) {
		if t := s.info.TypeOf(e); t != nil {
			if named, ok := types.Unalias(pointee(t)).(*types.Named); ok && named.Obj().Pkg() == s.pkg {
				names[named.Obj().Name()] = true
			}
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
			if name, args, _ := gosource.Directive(c.Text); name == "scenario" {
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

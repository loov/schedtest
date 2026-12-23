package compiler

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"slices"
	"strings"

	"github.com/loov/schedtest/internal/gosource"
)

// marked looks for a schedtest directive without arguments in a
// declaration's comments.
func marked(doc *ast.CommentGroup, tag string) bool {
	if doc != nil {
		for _, c := range doc.List {
			if name, args, _ := gosource.Directive(c.Text); name == tag && args == "" {
				return true
			}
		}
	}
	return false
}

// encoderHeader starts the state encoder for a named type.
func encoderHeader(b *bytes.Buffer, name string) {
	fmt.Fprintf(b, "\n// encode%[1]s appends the selected fields of %[2]s to the state key.\nfunc encode%[1]s(w *%s, s *schedtest.State){\n", upperFirst(name), name)
}

// encoders emits encoders for selected state structs and returns their names.
func (s *source) encoders(b *bytes.Buffer, file *ast.File) map[string]*types.TypeName {
	done := map[string]*types.TypeName{}
	for _, d := range file.Decls {
		decl, ok := d.(*ast.GenDecl)
		if !ok || decl.Tok != token.TYPE {
			continue
		}
		// A directive above a grouped declaration would select every type
		// in the group.
		if decl.Lparen.IsValid() && marked(decl.Doc, "state") {
			s.fail(decl, "put //schedtest:state on a type inside the group")
		}
		for _, spec := range decl.Specs {
			ts := spec.(*ast.TypeSpec)
			if s.State != "" {
				if !slices.Contains(s.states, ts.Name.Name) {
					continue
				}
			} else if !marked(decl.Doc, "state") && !marked(ts.Doc, "state") {
				continue
			}
			obj := s.info.Defs[ts.Name].(*types.TypeName)
			if _, ok := obj.Type().Underlying().(*types.Struct); !ok || obj.IsAlias() || ts.TypeParams != nil {
				s.fail(ts, "expected a named, non-generic state struct")
			}
			done[obj.Name()] = obj
			encoderHeader(b, obj.Name())
			prefix := ""
			if len(s.states) > 1 {
				prefix = obj.Name()
			}
			s.encode(b, ts, obj.Type(), "w", prefix, 0, map[types.Type]bool{})
			b.WriteString("}\n")
		}
	}
	return done
}

// encode walks a value's type to emit field and element encodings, checking
// for cycles along the current path.
func (s *source) encode(b *bytes.Buffer, n ast.Node, t types.Type, x, path string, depth int, stack map[types.Type]bool) {
	if stack[t] {
		s.fail(n, "recursive state at "+x)
	}
	// A repeated zero-sized struct can have exponentially many paths
	// to the same empty leaf. Keep a false entry for types that emitted
	// nothing, unless an omission makes the result specific to this path.
	cache := true
	for field := range s.omit {
		if path == "" || strings.HasPrefix(field, path+".") || strings.HasPrefix(field, path+"[]") {
			cache = false
			break
		}
	}
	if _, empty := stack[t]; cache && empty {
		return
	}
	start := b.Len()
	stack[t] = true
	s.useType(t)
	switch v := t.Underlying().(type) {
	case *types.Basic:
		method, cast := scalarEncoding(v)
		if method == "" {
			s.fail(n, "unsupported state at "+x)
		}
		fmt.Fprintf(b, "s.%s(%s(%s))\n", method, cast, x)
	case *types.Struct:
		for f := range v.Fields() {
			if f.Name() == "_" {
				continue
			}
			field := f.Name()
			if path != "" {
				field = path + "." + field
			}
			if _, skip := s.omit[field]; skip {
				s.omit[field] = true
				continue
			}
			if !f.Exported() && f.Pkg() != s.pkg {
				s.fail(n, "inaccessible field "+field)
			}
			s.encode(b, n, f.Type(), x+"."+f.Name(), field, depth, stack)
		}
	case *types.Array, *types.Slice:
		var elem types.Type
		if sl, ok := v.(*types.Slice); ok {
			fmt.Fprintf(b, "s.Bool(%s==nil);s.Int(cap(%s));s.Int(len(%s))\n", x, x, x)
			elem = sl.Elem()
		} else {
			elem = v.(*types.Array).Elem()
		}
		loop := b.Len()
		fmt.Fprintf(b, "for i%d:=range %s{\n_ = i%d\n", depth, x, depth)
		body := b.Len()
		s.encode(b, n, elem, fmt.Sprintf("%s[i%d]", x, depth), path+"[]", depth+1, stack)
		if b.Len() == body {
			b.Truncate(loop)
		} else {
			b.WriteString("}\n")
		}
	default:
		s.fail(n, "unsupported state at "+x)
	}
	if cache && b.Len() == start {
		stack[t] = false
	} else {
		delete(stack, t)
	}
}

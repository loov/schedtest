package contract

import (
	"fmt"
	"go/ast"
	"go/types"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/loov/schedtest/internal/gosource"
)

// Analysis finds the declared lock order in the functions whose names start
// with LockOrderPrefix. LockBefore takes the type and field of both locks,
// LockBy those of one lock and its key. The position of the directive comes
// last.
const (
	LockOrderPrefix = "schedtest_lockorder"
	LockBefore      = "schedtest_lockBefore"
	LockBy          = "schedtest_lockBy"
)

// lockOrder parses a lock order directive into calls of the stubs that
// carry it to analysis. "A.f < B.g < C.h" says an actor takes A.f before
// B.g and B.g before C.h. "A.f by k" says it takes two A.f locks in
// increasing order of the integer field k of their values.
func (c *fileContracts) lockOrder(cm *ast.Comment) (string, error) {
	_, text, _ := gosource.Directive(cm.Text)
	text, _, _ = strings.Cut(text, "//")
	pos := c.fs.Position(cm.Slash)
	site := strconv.Quote(fmt.Sprintf("%s:%d", filepath.Base(pos.Filename), pos.Line))
	fail := func(format string, args ...any) (string, error) {
		return "", fmt.Errorf("%s: schedtest:lockorder: %s", pos, fmt.Sprintf(format, args...))
	}
	// class resolves Type.field to the qualified type and its struct.
	class := func(name string) (string, string, *types.Struct, error) {
		name = strings.TrimSpace(name)
		typ, field, ok := strings.Cut(name, ".")
		obj, _ := c.pkg.Scope().Lookup(typ).(*types.TypeName)
		if !ok || obj == nil {
			return "", "", nil, fmt.Errorf("%s: schedtest:lockorder: %q is not Type.field of a type in this package", pos, name)
		}
		// Locks have the class of the defined type. An alias has no class
		// of its own in the interpreter.
		named, ok := types.Unalias(obj.Type()).(*types.Named)
		if !ok {
			return "", "", nil, fmt.Errorf("%s: schedtest:lockorder: %s is an alias of a type without a name", pos, typ)
		}
		if named.TypeArgs().Len() > 0 {
			return "", "", nil, fmt.Errorf("%s: schedtest:lockorder: %s is one instance of the generic type %s; the order covers every instance, so name that type in its own package", pos, typ, named.Obj().Name())
		}
		if st, ok := named.Underlying().(*types.Struct); ok {
			for f := range st.Fields() {
				if field != "_" && f.Name() == field && (syncType(f.Type()) == "sync.Mutex" || syncType(f.Type()) == "sync.RWMutex") {
					return strconv.Quote(ClassName(named)), strconv.Quote(field), st, nil
				}
			}
		}
		return "", "", nil, fmt.Errorf("%s: schedtest:lockorder: %s has no sync.Mutex or sync.RWMutex field %s", pos, typ, field)
	}
	if words := strings.Fields(text); len(words) == 3 && words[1] == "by" {
		lock, key := words[0], words[2]
		typ, field, st, err := class(lock)
		if err != nil {
			return "", err
		}
		for f := range st.Fields() {
			if b, ok := f.Type().Underlying().(*types.Basic); ok && key != "_" && f.Name() == key && b.Info()&types.IsInteger != 0 {
				c.needed[LockBy] = true
				return fmt.Sprintf("\t%s(%s, %s, %q, %s)\n", LockBy, typ, field, key, site), nil
			}
		}
		typ, _, _ = strings.Cut(lock, ".")
		return fail("%s has no integer field %s", typ, key)
	}
	names := strings.Split(text, "<")
	if len(names) < 2 {
		return fail("write A.f < B.g or A.f by key")
	}
	at, af, _, err := class(names[0])
	if err != nil {
		return "", err
	}
	var calls strings.Builder
	for _, name := range names[1:] {
		bt, bf, _, err := class(name)
		if err != nil {
			return "", err
		}
		fmt.Fprintf(&calls, "\t%s(%s, %s, %s, %s, %s)\n", LockBefore, at, af, bt, bf, site)
		at, af = bt, bf
	}
	c.needed[LockBefore] = true
	return calls.String(), nil
}

// ClassName names a type for its lock classes. A type declared inside a
// function has none, since a lock order cannot name it.
func ClassName(t *types.Named) string {
	obj := t.Obj()
	if obj.Pkg() == nil || obj.Pkg().Scope().Lookup(obj.Name()) != obj {
		return ""
	}
	return obj.Pkg().Path() + "." + obj.Name()
}

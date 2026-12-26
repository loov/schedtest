package schedtest

import (
	"crypto/sha256"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"

	"github.com/loov/schedtest/internal/gosource"
)

// Reflection omits local declaration identities. Only restrict a replay
// to this executable when the package could have a local declaration of
// the named type. Locals can promote methods but cannot declare them.
func mayBeLocal(t reflect.Type) bool {
	if t.NumMethod() != 0 && t.Kind() != reflect.Struct && t.Kind() != reflect.Interface {
		return false
	}
	pkg, err := gosource.Resolve(startDir, t.PkgPath())
	if err != nil || len(pkg.CgoFiles) != 0 {
		return true
	}
	files := pkg.GoFiles
	if pkg.Dir == startDir {
		files = slices.Concat(files, pkg.TestGoFiles)
	}
	name, _, _ := strings.Cut(t.Name(), "[")
	global := false
	for _, file := range files {
		path := filepath.Join(pkg.Dir, file)
		data, err := pkg.Build.ReadFile(path)
		if err != nil {
			return true
		}
		src, err := parser.ParseFile(token.NewFileSet(), path, data, parser.SkipObjectResolution)
		if err != nil {
			return true
		}
		local := false
		ast.PreorderStack(src, nil, func(n ast.Node, stack []ast.Node) bool {
			decl, ok := n.(*ast.TypeSpec)
			if ok && !decl.Assign.IsValid() && decl.Name.Name == name {
				if _, nested := stack[len(stack)-2].(*ast.DeclStmt); nested {
					local = true
				} else {
					global = true
				}
			}
			return !local
		})
		if local {
			return true
		}
	}
	return !global
}

// A named Go type has a static descriptor. Its offset from another
// descriptor in the same executable survives address randomization.
// Never compare those offsets across different builds.
func localTypeKey(t reflect.Type) (string, error) {
	ref, base := reflect.ValueOf(t), reflect.ValueOf(reflect.TypeFor[int]())
	if ref.Kind() != reflect.Pointer || base.Kind() != reflect.Pointer {
		return "", fmt.Errorf("no type descriptor for %v", t)
	}
	hash, err := executableHash()
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("@%x+%x", hash, ref.Pointer()-base.Pointer()), nil
}

var executableHash = sync.OnceValues(func() ([]byte, error) {
	name, err := os.Executable()
	if err != nil {
		return nil, err
	}
	f, err := os.Open(name) //nolint:forbidigo // the running executable
	if err != nil {
		return nil, err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return nil, err
	}
	return h.Sum(nil), nil
})

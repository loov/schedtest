package native

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/parser"
	"go/token"
	"os"
	"strings"

	"github.com/loov/schedtest/internal/gosource"
)

// writeOverlay writes an overlay file unless there is nothing to replace.
func writeOverlay(path string, replace map[string]string) (string, error) {
	if len(replace) == 0 {
		return "", nil
	}
	data, err := json.Marshal(struct{ Replace map[string]string }{replace})
	if err != nil {
		return "", err
	}
	return path, os.WriteFile(path, data, 0600)
}

// stage writes a temporary test file and maps its destination in the build
// overlay. Each destination can have only one replacement.
func stage(dir, dst string, code []byte, replace map[string]string) error {
	if _, ok := replace[dst]; ok {
		return fmt.Errorf("schedtest: %s staged twice in the test overlay", dst)
	}
	f, err := os.CreateTemp(dir, "package*_test.go")
	if err != nil {
		return err
	}
	_, err = f.Write(code)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	replace[dst] = f.Name()
	return nil
}

// checkDirectives reports whether a file requests native gates. Leave
// syntax errors to go test so it can report them with other build errors.
func checkDirectives(name string, data []byte, external bool) (bool, error) {
	if !bytes.Contains(data, []byte("schedtest:")) {
		return false, nil
	}
	fs := token.NewFileSet()
	file, err := parser.ParseFile(fs, name, data, parser.ParseComments|parser.SkipObjectResolution)
	if err != nil {
		return false, nil
	}
	if err := gosource.CheckDirectives(fs, file); err != nil {
		return false, err
	}
	var gates bool
	for _, group := range file.Comments {
		for _, c := range group.List {
			tag, args, _ := gosource.Directive(c.Text)
			if tag != "native" {
				continue
			}
			switch {
			case external:
				return false, fmt.Errorf("%v: external test packages cannot hold //schedtest:native", fs.Position(c.Pos()))
			case args != "":
				return false, fmt.Errorf("%v: //schedtest:native takes no arguments", fs.Position(c.Pos()))
			case !strings.HasSuffix(name, "_test.go"):
				return false, fmt.Errorf("%v: //schedtest:native must be in a test file", fs.Position(c.Pos()))
			}
			gates = true
		}
	}
	return gates, nil
}

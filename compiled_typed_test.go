package schedtest

import (
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/scanner"
	"go/token"
	"go/types"
	"os"
	"path/filepath"
	"testing"

	"github.com/loov/schedtest/internal/compiler"
	"github.com/loov/schedtest/internal/typed"
	"golang.org/x/tools/go/ssa"
)

// The generated declarations must stand alone. Only the test adapter
// imports schedtest to drive them and compare against managed frames.
func TestTypedContinuations(t *testing.T) {
	pkg := loadTestPackage(t, structDir)
	fixtures := []struct {
		name   string
		checks machineChecks
	}{
		{"GuardedTree", graph(13, 15, 3, 3)},
		{"Recursion", graph(61, 75, 15, 15)},
		{"Trees", graph(5, 5, 1, 1)},
		{"DeepTree", graph(66, 66, 1, 1)},
		{"Multi", graph(20, 23, 4, 4)},
		{"Mutual", graph(1, 1, 1, 1)},
		{"DeepSum", graph(18, 18, 1, 1)},
		{"SwapDepths", graph(5, 5, 1, 1)},
		{"GuardPrefix", graph(3, 3, 1, 1)},
		{"ReturnGuard", graph(3, 3, 1, 1)},
	}
	files := map[string]string{}
	var d fixtureDriver
	var roots []*ssa.Function
	ids := make([][]string, len(fixtures))
	for i, tc := range fixtures {
		fn := pkg.Func(tc.name)
		prefix := fmt.Sprintf("typed%d_", i)
		code, err := typed.Compile(fn, prefix+"worldSSA", 20)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		fset := token.NewFileSet()
		file, err := parser.ParseFile(fset, "generated.go", "package standalone\n"+string(code), 0)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := new(types.Config).Check("standalone", fset, []*ast.File{file}, nil); err != nil {
			t.Fatalf("%s: %v\n%s", tc.name, err, code)
		}
		var src compiler.Source
		src.Line("package %s", pkg.Pkg.Name())
		src.Line("import @st %q", "github.com/loov/schedtest")
		src.Line("%s", code)
		src.Line(`func @machineSSA() @st.Machine[@worldSSA] {
			m := @st.Machine[@worldSSA]{
				Actors: 1,
				Access: func(@worldSSA,int)@st.Access{return @st.Access{}},
				Mutation: &@st.Mutation[@worldSSA]{
					Bind: @st.TrackPart[@worldSSA],
					Offer: func(s *@worldSSA, _ int)(string,int){return s.Offer()},
					Access: func(*@worldSSA,int)@st.Access{return @st.Access{}},
					Apply: func(s *@worldSSA,c @st.Choice){s.Resume(c.Variant)},
				},
				Offer: func(s @worldSSA, _ int)(string,int){return s.Offer()},
				Resume: func(s @worldSSA,c @st.Choice) @worldSSA {s.Resume(c.Variant);return s},
				Check: func(s @worldSSA)error {
					if s.Limited {return @st.Limitation("typed call depth")}
					if s.Assertion {return @st.Violation(s.Fault)}
 if s.Fault!="" {return @st.NewModelPanic(s.Fault,"string")}
					return nil
				},
			}
			@st.BindEntry(&m,nil)
			return m
		}`)
		src = append(src, modelFactory(fn)...)
		addFixtureSource(t, structDir, files, prefix+"layout", src.Bind(prefix))
		ids[i], _ = d.bind(prefix, fn, tc.checks)
		roots = append(roots, fn)
	}
	addManagedReference(t, structDir, files, roots...)
	bin := d.build(t, structDir, pkg.Pkg.Name(), files)
	for i, tc := range fixtures {
		t.Run(tc.name, func(t *testing.T) { runChecks(t, structDir, bin, tc.name, ids[i]) })
	}
}

// Compile and run outside the schedtest module. The isolated program
// receives only its generated Go declarations and the test driver.
func TestTypedStandalone(t *testing.T) {
	pkg := loadTestPackage(t, structDir)
	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, "go.mod"), []byte("module standalone\n\ngo 1.26\n"))
	fixed := loadTestPackage(t, "internal/compilertest/fixed")
	for _, fn := range []*ssa.Function{pkg.Func("GuardedTree"), pkg.Func("Increasing"), fixed.Func("HelperArg"), pkg.Func("FramePairFault")} {
		name := fn.Name()
		code, err := typed.Compile(fn, name, 1)
		if err != nil {
			t.Fatal(err)
		}
		writeTestFile(t, filepath.Join(dir, name+".go"), append([]byte("package standalone\n"), code...))
	}
	driver, err := os.ReadFile("internal/typed/testdata/standalone_test.go")
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(dir, "standalone_test.go"), driver)
	t.Setenv("GOWORK", "off")
	t.Setenv("GOFLAGS", "")
	t.Setenv("GOPROXY", "off")
	checkOverlaySuite(t, dir, "TestStackLimit", "TestSnapshot", "TestFaults")
}

func TestTypedRejections(t *testing.T) {
	pkg := loadTestPackage(t, structDir)
	for _, name := range []string{"StackWrite", "RecordPointer", "BranchLoop", "SharedReturns"} {
		t.Run(name, func(t *testing.T) {
			fn := pkg.Func(name)
			src, err := typed.Compile(fn, "State", 8)
			d, ok := errors.AsType[*scanner.Error](err)
			if len(src) != 0 || !ok || !d.Pos.IsValid() || d.Pos.Filename == "" {
				t.Fatalf("want source rejection for %s, got %v", fn, err)
			}
		})
	}
}

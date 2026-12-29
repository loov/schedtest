package schedtest

import (
	"fmt"
	"strings"
	"testing"

	"golang.org/x/tools/go/ssa"
)

func TestCompiledSharedMemory(t *testing.T) {
	const dir = "internal/modeltest"
	pkg := loadTestPackage(t, dir)
	fn := pkg.Func("lostUpdate")
	a, err := analyze(fn, ModelConfig{SharedMemory: true})
	if err != nil {
		t.Fatal(err)
	}
	src, err := emitFixed(fn, &a)
	if err != nil {
		t.Fatal(err)
	}
	compareFixedFixture(t, dir, "memory", appendModelFactory(fn, src), fn)
}

// An address can reach a helper through a parameter or an alias.
// Heap cells hidden by expansion, including a closure local and a
// captured pointer, also need gates. Reject these until we can track
// the actual address on every resume.
func TestCompiledSharedMemoryLimits(t *testing.T) {
	pkg := depthPackage(t, []byte(`package structcase

import st "github.com/loov/schedtest"

func memoryIncrement[T ~int](p *T){ *p++ }
func ScalarAlias(s *st.Scenario) {
	var n int
	s.Go("increment",func(a *st.Actor){
		for range 2 {
			p:=&n
			memoryIncrement(p)
		}
	})
}
func CapturedPointer(s *st.Scenario) {
	var n int
	p := &n
	s.Go("increment",func(*st.Actor){ *p++ })
}
func DynamicIndex(s *st.Scenario) {
	var n int
	data:=[]int{1}
	s.Go("increment",func(a *st.Actor){ n+=data[a.Choose("index",1)] })
}
func noView() []int {return nil}
func NilResult(s *st.Scenario) {
	var n int
	s.Go("increment",func(*st.Actor){n+=noView()[0]})
}
func LocalCapture(s *st.Scenario) {
	var n int
	s.Go("increment",func(*st.Actor){
		var local int
		inc:=func(){local++}
		inc()
		n+=local
	})
}
`))
	for _, name := range []string{"ScalarAlias", "CapturedPointer", "DynamicIndex", "LocalCapture", "NilResult"} {
		t.Run(name, func(t *testing.T) {
			fn := pkg.Func(name)
			a, err := analyze(fn, ModelConfig{SharedMemory: true})
			if err != nil {
				t.Fatal(err)
			}
			_, err = emitFixed(fn, &a)
			if name == "ScalarAlias" || name == "DynamicIndex" {
				if err != nil {
					t.Fatal(err)
				}
			} else if err == nil || !strings.Contains(err.Error(), "depth_bench_test.go:") {
				t.Fatalf("want source diagnostic, got %v", err)
			}
		})
	}
}

// A captured slice requires a read for the header and a second read
// for the element. The helper receives the element address, so it
// must not load the header a second time.
func TestCompiledProtectedMemory(t *testing.T) {
	const dir = "internal/modeltest"
	pkg := loadTestPackage(t, dir)
	fn := pkg.Func("TestProtectedMemory").AnonFuncs[0]
	src, err := compileSharedMachine(fn)
	if err != nil {
		t.Fatal(err)
	}
	pos := fn.Prog.Fset.Position(fn.Pos())
	src = fmt.Appendf(src, "\nfunc modelSSA(cfg st.ModelConfig)(st.Machine[st.ModelState],error){cfg.SharedMemory=true;return st.CompileLiteral(cfg,%q,%d)}\n", pos.Filename, pos.Line)
	checkCompiledGraph(t, dir, fn, src, 50, 68, 19, 20, 0)
}

func TestCompiledSharedMemoryAliases(t *testing.T) {
	setTestOverlay(t, map[string]string{})
	out, err := testBoundary(t, "-run", "^TestShared(Aliases|IndexBounds|LockHistory|Replacement|NoAccess)$", ".")
	if err != nil {
		t.Fatal(err, out)
	}
}

func TestCompiledSharedMemoryIndex(t *testing.T) {
	const dir = "internal/ssac/testdata/indexmem"
	pkg := loadTestPackage(t, dir)
	checkSharedLoop(t, dir, pkg.Func("Chosen"), 52, 87, 38, 252)
	checkSharedLoop(t, dir, pkg.Func("Changed"), 36, 54, 21, 70)
}

func TestCompiledSharedMemoryHeaders(t *testing.T) {
	const dir = "internal/ssac/testdata/indexmem"
	pkg := loadTestPackage(t, dir)
	for _, name := range []string{"Replace", "Shift"} {
		t.Run(name, func(t *testing.T) {
			checkSharedLoop(t, dir, pkg.Func(name), 49, 77, 31, 210)
		})
	}
}

func TestCompiledSharedMemoryCases(t *testing.T) {
	const dir = "internal/ssac/testdata/indexmem"
	pkg := loadTestPackage(t, dir)
	for _, tc := range []struct {
		name, input string
		pointer     bool
	}{
		{"Scalar", "2", false},
		{"Pair", "[2]int{4,2}", false},
		{"Pointed", "new(int)", true},
		{"Fields", "&Input{2,4}", true},
		{"FieldValue", "Input{2,4}", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fn := pkg.Func(tc.name)
			if tc.pointer {
				checkSharedCaseGraph(t, dir, fn, tc.input, 27, 42, 17, 70)
			} else {
				checkSharedCaseGraph(t, dir, fn, tc.input, 18, 26, 10, 20)
			}
		})
	}
	setTestOverlay(t, map[string]string{})
	runGoTests(t, dir, "TestSharedCases", "TestSharedPointers")
}

func TestCompiledSharedMemoryReturns(t *testing.T) {
	const dir = "internal/ssac/testdata/indexmem"
	fn := loadTestPackage(t, dir).Func("Returned")
	checkFixedGraph(t, dir, fn, 13, 19, 8, 9)
	checkSharedLoop(t, dir, fn, 78, 132, 58, 825)
}

func checkSharedCaseGraph(t *testing.T, dir string, fn *ssa.Function, input string, states, steps, runs, all int) {
	t.Helper()
	src, err := compileSharedMachine(fn)
	if err != nil {
		t.Fatal(err)
	}

	src = fmt.Appendf(src, `
func graphMachineSSA()st.Machine[worldSSA]{
 m,err:=machineSSA(%s)
 if err!=nil{panic(err)}
 return m
}
func modelSSA(cfg st.ModelConfig)(st.Machine[st.ModelState],error){
 cfg.SharedMemory=true
 return st.CompileCaseWithConfig(cfg,%s,%s)
}
`, input, input, fn.Name())

	checkBoundGraph(t, dir, fn, src, states, steps, runs, all, 0)
}

func TestCompiledSharedGrid(t *testing.T) {
	const dir = "internal/ssac/testdata/caseinput"
	const input = "&grid{Cells:[2][3]int{{1,2,2},{2,3,1}},Limit:7}"
	pkg := loadTestPackage(t, dir)
	checkSharedCaseGraph(t, dir, pkg.Func("Grid"), input, 102, 177, 79, 990)
	checkSharedCaseGraph(t, dir, pkg.Func("DynamicRow"), input, 243, 422, 188, 4290)
}

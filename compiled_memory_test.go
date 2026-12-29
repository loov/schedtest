package schedtest

import (
	"fmt"
	"strings"
	"testing"

	"golang.org/x/tools/go/ssa"
)

func TestCompiledSharedMemory(t *testing.T) {
	pkg := loadTestPackage(t, modelDir)
	fn := pkg.Func("lostUpdate")
	a, err := analyze(fn, ModelConfig{SharedMemory: true})
	if err != nil {
		t.Fatal(err)
	}
	src, err := emitFixed(fn, &a)
	if err != nil {
		t.Fatal(err)
	}
	compareFixedFixture(t, modelDir, "_checks/memory.go", appendModelFactory(fn, src), fn)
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
	pkg := loadTestPackage(t, modelDir)
	fn := fixtureSetup(t, pkg.Func("TestProtectedMemory"), "")
	src, err := compileSharedMachine(fn)
	if err != nil {
		t.Fatal(err)
	}
	pos := offsetOf(fn)
	src = fmt.Appendf(src, "\nfunc modelSSA(cfg st.ModelConfig)(st.Machine[st.ModelState],error){cfg.SharedMemory=true;return st.CompileLiteral(cfg,%q,%d)}\n", pos.file, pos.offset)
	checkCompiledGraph(t, modelDir, fn, src, 50, 68, 19, 20, 0)
}

func TestCompiledSharedMemoryAliases(t *testing.T) {
	setTestOverlay(t, map[string]string{})
	runGoTests(t, boundaryDir, "TestSharedAliases", "TestSharedIndexBounds", "TestSharedLockHistory", "TestSharedReplacement", "TestSharedNoAccess")
}

func TestCompiledSharedMemoryIndex(t *testing.T) {
	pkg := loadTestPackage(t, indexDir)
	checkSharedLoop(t, indexDir, pkg.Func("Chosen"), 52, 87, 38, 252)
	checkSharedLoop(t, indexDir, pkg.Func("Changed"), 36, 54, 21, 70)
}

func TestCompiledSharedMemoryHeaders(t *testing.T) {
	pkg := fixturePackage(indexDir)
	for _, name := range []string{"Replace", "Shift"} {
		t.Run(name, func(t *testing.T) {
			checkSharedLoop(t, indexDir, pkg(t).Func(name), 49, 77, 31, 210)
		})
	}
}

func TestCompiledSharedMemoryCases(t *testing.T) {
	pkg := fixturePackage(indexDir)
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
			fn := pkg(t).Func(tc.name)
			if tc.pointer {
				checkSharedCaseGraph(t, indexDir, fn, tc.input, 27, 42, 17, 70)
			} else {
				checkSharedCaseGraph(t, indexDir, fn, tc.input, 18, 26, 10, 20)
			}
		})
	}
	setTestOverlay(t, map[string]string{})
	runGoTests(t, indexDir, "TestSharedCases", "TestSharedPointers")
}

func TestCompiledSharedMemoryReturns(t *testing.T) {
	fn := loadTestPackage(t, indexDir).Func("Returned")
	checkFixedGraph(t, indexDir, fn, 13, 19, 8, 9)
	checkSharedLoop(t, indexDir, fn, 78, 132, 58, 825)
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

	runMachineChecks(t, dir, fn, src, graphCheck("graphMachineSSA", states, steps, runs, all, 0))
}

func TestCompiledSharedGrid(t *testing.T) {
	const input = "&grid{Cells:[2][3]int{{1,2,2},{2,3,1}},Limit:7}"
	pkg := loadTestPackage(t, caseDir)
	checkSharedCaseGraph(t, caseDir, pkg.Func("Grid"), input, 102, 177, 79, 990)
	checkSharedCaseGraph(t, caseDir, pkg.Func("DynamicRow"), input, 243, 422, 188, 4290)
}

func TestCompiledAssertionWrites(t *testing.T) {
	runGoTests(t, selectDir, "TestModelAssertionWrites")
	setTestOverlay(t, map[string]string{})
	runGoTests(t, selectDir, "TestAssertionWrites")
}

func TestCompiledSharedChannels(t *testing.T) {
	pkg := fixturePackage(selectDir)
	t.Run("close", func(t *testing.T) { checkSharedLoop(t, selectDir, pkg(t).Func("SharedClose"), 17, 25, 10, 20) })
	t.Run("send", func(t *testing.T) { checkSharedLoop(t, selectDir, pkg(t).Func("SharedSend"), 13, 19, 7, 18) })
	t.Run("callback", func(t *testing.T) {
		fn := pkg(t).Func("SharedCallbackClose")
		checkFixedGraph(t, selectDir, fn, 12, 16, 6, 6)
		checkSharedLoop(t, selectDir, fn, 55, 89, 37, 406)
	})
	for _, tc := range []struct {
		name             string
		ordinary, shared [4]int
	}{
		{"SharedSelectClose", [4]int{7, 10, 4, 4}, [4]int{23, 38, 16, 56}},
		{"SharedCASClose", [4]int{30, 44, 17, 40}, [4]int{55, 89, 37, 406}},
		{"SharedLengthClose", [4]int{25, 35, 13, 23}, [4]int{62, 102, 43, 827}},
		{"SharedDefaultClose", [4]int{25, 35, 13, 17}, [4]int{70, 117, 50, 1556}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fn := pkg(t).Func(tc.name)
			x, y := tc.ordinary, tc.shared
			checkFixedGraph(t, selectDir, fn, x[0], x[1], x[2], x[3])
			checkSharedLoop(t, selectDir, fn, y[0], y[1], y[2], y[3])
		})
	}
}

func TestFixedElementPublication(t *testing.T) {
	pkg := loadTestPackage(t, structDir)
	for _, tc := range []struct {
		name, frame              string
		states, steps, runs, all int
	}{
		{"PublishReturned", "", 19, 28, 11, 20},
		{"PublishTuple", "", 7, 7, 2, 2},
		{"PublishScalar", "", 2, 2, 1, 1},
		{"PublishBorrow", "chooseElement", 5, 5, 2, 2},
		{"BorrowCell", "", 8, 9, 2, 2},
		{"SetupGetter", "", 3, 3, 1, 1},
		{"MixedBorrow", "chooseElement", 5, 5, 2, 2},
		{"PointerResult", "addressPair", 10, 11, 4, 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fn := pkg.Func(tc.name)
			checkFixedGraph(t, structDir, fn, tc.states, tc.steps, tc.runs, tc.all)
			if tc.frame != "" {
				code := frameCode(t, fn, pkg.Func(tc.frame))
				checkCompiledGraph(t, structDir, fn, code, tc.states, tc.steps, tc.runs, tc.all, 0)
			}
		})
	}
	if _, err := compileFixedSetup(pkg.Func("NilBorrow")); err == nil || !strings.Contains(err.Error(), "element.go:") {
		t.Fatalf("missing source diagnostic: %v", err)
	}
}

func TestFixedRowCopy(t *testing.T) {
	const dir = "internal/ssac/testdata/rowcopy"
	checkFixedGraph(t, dir, loadTestPackage(t, dir).Func("Copy"), 4, 5, 2, 2)
}

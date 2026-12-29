package schedtest

import (
	_ "embed"
	"fmt"
	"strings"
	"testing"
)

//go:embed internal/modeltest/_checks/memory.go
var probeMemory []byte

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
	compareFixedFixture(t, modelDir, probeMemory, appendModelFactory(fn, src), fn)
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

func TestCompiledSharedMemoryReturns(t *testing.T) {
	fn := loadTestPackage(t, indexDir).Func("Returned")
	checkFixedGraph(t, indexDir, fn, 13, 19, 8, 9)
	checkSharedLoop(t, indexDir, fn, 78, 132, 58, 825)
}

func TestCompiledSharedChannels(t *testing.T) {
	pkg := fixturePackage(selectDir)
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

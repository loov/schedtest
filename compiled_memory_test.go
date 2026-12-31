package schedtest

import (
	_ "embed"
	"testing"

	"github.com/loov/schedtest/internal/fixturetest/fixtureargs"
)

func TestCompiledSharedMemory(t *testing.T) {
	runProbes(t, modelDir, true, []modelProbe{{name: "lostUpdate", owner: "lostUpdate", checks: pairedProbe("SharedMemory")}})
}

// A scalar can reach the same operation through a parameter, a
// captured pointer, a dynamic subscript or a local closure.
func TestCompiledSharedMemoryLimits(t *testing.T) {
	pkg := depthPackage(t, []byte(`package structcase

import "github.com/loov/schedtest"

func memoryIncrement[T ~int](p *T){ *p++ }
func ScalarAlias(s *schedtest.Scenario) {
	var n int
	s.Go("increment",func(a *schedtest.Actor){
		for range 2 {
			p:=&n
			memoryIncrement(p)
		}
	})
}
func CapturedPointer(s *schedtest.Scenario) {
	var n int
	p := &n
	s.Go("increment",func(*schedtest.Actor){ *p++ })
}
func DynamicIndex(s *schedtest.Scenario) {
	var n int
	data:=[]int{1}
	s.Go("increment",func(a *schedtest.Actor){ n+=data[a.Choose("index",1)] })
}
func noView() []int {return nil}
func NilResult(s *schedtest.Scenario) {
	var n int
	s.Go("increment",func(*schedtest.Actor){n+=noView()[0]})
}
func LocalCapture(s *schedtest.Scenario) {
	var n int
	s.Go("increment",func(*schedtest.Actor){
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
			_, err = emitSnapshot(fn, &a)
			if name != "NilResult" {
				if err != nil {
					t.Fatal(err)
				}
			} else if !diagnosticAt(err, "depth_bench_test.go", 0) {
				t.Fatalf("want source diagnostic, got %v", err)
			}
		})
	}
}

// A captured slice requires a read for the header and a second read
// for the element. The helper receives the element address, so it
// must not load the header a second time.
func TestCompiledProtectedMemory(t *testing.T) {
	runProbes(t, modelDir, true, []modelProbe{modelGraph("TestProtectedMemory", 50, 68, 19, 20)})
}

func TestTypedReaderOwners(t *testing.T) {
	checkTyped(t, readerOwnerDir, false, []typedFixture{
		{"Grouped", graph(55, 122, 68, 492)},
		{"Stranded", graph(51, 114, 64, 448)},
		{"Nested", graph(15, 27, 13, 22)},
		{"Gap", graph(26, 43, 18, 86)},
		{"Store", graph(9, 12, 4, 4)},
	})
}

func TestTypedOptionalPointers(t *testing.T) {
	checkTyped(t, effectsDir, true, []typedFixture{
		{"runtimePointer", graph(4, 5, 2, 2)},
		{"runtimePointerRead", graph(6, 7, 2, 2)},
		{"runtimePointerEntry", graph(5, 6, 2, 2)},
	})
	rejectTyped(t, structDir, "DistinctSlotTargets")
}

func TestTypedAliases(t *testing.T) {
	checkTyped(t, structDir, false, []typedFixture{
		{"Escape", graph(2, 2, 1, 1)}, {"EscapeElementArg", graph(1, 1, 1, 1)},
		{"PointerResult", graph(10, 11, 4, 4)}, {"BorrowCell", graph(8, 9, 2, 2)},
		{"ReturnClosure", graph(2, 2, 1, 1)},
	})
	checkTyped(t, structDir, true, []typedFixture{
		{"Escape", graph(8, 8, 1, 1)}, {"EscapeElementArg", graph(4, 4, 1, 1)},
		{"PointerResult", graph(26, 36, 13, 28)}, {"BorrowCell", graph(36, 37, 2, 2)},
		{"ReturnClosure", graph(5, 5, 1, 1)},
	})
	rejectTyped(t, structDir, "NilElementResult", "RepeatedCell")
}

func TestTypedPointerSlots(t *testing.T) {
	// Only this actor can read its pointer slots. Dropping them at
	// exit merges the two terminal states for the two private targets.
	private := func(states, steps, runs int) machineChecks {
		return machineChecks{graph: graphCheck(states, steps, runs, runs, 1)}
	}
	cleared := machineChecks{graph: &fixtureargs.Graph{Paths: 2, Panics: 1}}
	checkTyped(t, structDir, false, []typedFixture{
		{"ClearSlot", cleared},
		{"PublishTuple", private(6, 7, 2)},
		{"PublishScalar", graph(2, 2, 1, 1)},
		{"PublishBorrow", private(4, 5, 2)},
		{"SetupGetter", graph(3, 3, 1, 1)},
		{"MixedBorrow", graph(5, 5, 2, 2)},
		{"PublishDepth", private(7, 10, 4)},
	})
	checkTyped(t, structDir, true, []typedFixture{
		{"ClearSlot", cleared},
		{"PublishTuple", private(29, 30, 2)},
		{"PublishScalar", graph(8, 8, 1, 1)},
		{"PublishBorrow", private(20, 21, 2)},
		{"SetupGetter", graph(11, 11, 1, 1)},
		{"MixedBorrow", graph(20, 20, 2, 2)},
		{"PublishDepth", private(22, 25, 4)},
	})
}

func TestTypedAddressResults(t *testing.T) {
	checkTyped(t, structDir, false, []typedFixture{
		{"FreshCells", graph(8, 9, 2, 2)},
		{"PublishCell", graph(19, 28, 11, 20)},
		{"PublishReturned", graph(19, 28, 11, 20)},
		{"CellPair", graph(6, 9, 4, 4)},
		{"ReturnPair", graph(12, 13, 4, 4)},
		{"StackDiscardTuple", graph(7, 7, 1, 1)},
		{"DifferentBackings", graph(3, 3, 2, 2)},
		{"FrameAddresses", graph(7, 9, 4, 4)},
		{"StackFixedRoots", graph(27, 52, 26, 56)},
		{"StackPrivateCallers", graph(7, 7, 1, 1)},
		{"StackTreePrivate", graph(3, 3, 1, 1)},
		{"ForwardTreeRoot", graph(18, 18, 1, 1)},
		{"PointerDepth", graph(112, 116, 15, 15)},
		{"PointerResults", graph(32, 38, 10, 10)},
		{"SilentRoot", graph(6, 7, 3, 3)},
	})
	checkTyped(t, structDir, true, []typedFixture{
		{"FreshCells", graph(20, 21, 2, 2)},
		{"PublishCell", graph(115, 202, 89, 12870)},
		{"PublishReturned", graph(104, 182, 80, 12870)},
		{"CellPair", graph(23, 26, 4, 4)},
		{"ReturnPair", graph(60, 61, 4, 4)},
		{"StackDiscardTuple", graph(23, 23, 1, 1)},
		{"DifferentBackings", graph(7, 7, 2, 2)},
		{"FrameAddresses", graph(25, 27, 4, 4)},
		{"StackFixedRoots", graph(782, 1540, 783, 0)}, // 775,200 schedules
		{"StackPrivateCallers", graph(23, 23, 1, 1)},
		{"StackTreePrivate", graph(9, 9, 1, 1)},
		{"ForwardTreeRoot", graph(67, 67, 1, 1)},
		{"PointerDepth", graph(1300, 1595, 340, 12341)},
		{"PointerResults", graph(213, 304, 100, 2600)},
		{"SilentRoot", graph(43, 55, 17, 45)},
	})
}

func TestTypedElementArguments(t *testing.T) {
	checkTyped(t, structDir, false, []typedFixture{{"PrivateSlots", graph(8, 12, 5, 6)}, {"ElementCopy", graph(5, 5, 2, 2)}, {"ElementView", graph(5, 5, 2, 2)}, {"ElementResult", graph(6, 6, 2, 2)}, {"ElementArg", graph(12, 13, 4, 4)}, {"ArrayArg", graph(3, 3, 2, 2)}, {"ArraySites", graph(4, 4, 1, 1)}})
	checkTyped(t, structDir, true, []typedFixture{{"ArrayArg", graph(9, 9, 2, 2)}, {"ArraySites", graph(17, 17, 1, 1)}})
	rejectTyped(t, structDir, "RebindCopy")
}

func TestTypedRecords(t *testing.T) {
	checkTyped(t, structDir, false, []typedFixture{{"LocalRecords", graph(4, 4, 1, 1)}, {"Results", graph(11, 11, 2, 2)}, {"Nested", graph(38, 52, 15, 16)}})
	checkTyped(t, structDir, true, []typedFixture{{"LocalRecords", graph(9, 9, 1, 1)}, {"Results", graph(23, 23, 2, 2)}, {"Nested", graph(86, 116, 31, 32)}})
	checkTyped(t, structDir, false, []typedFixture{{"IndexedFields", graph(5, 5, 2, 2)}, {"DeferredFields", graph(5, 5, 2, 2)}})
	checkTyped(t, structDir, true, []typedFixture{{"IndexedFields", graph(11, 11, 2, 2)}, {"DeferredFields", graph(23, 23, 2, 2)}})
}

func TestTypedMatrix(t *testing.T) {
	checkTyped(t, sliceDir, false, []typedFixture{{"MatrixCopy", graph(7, 7, 2, 2)}})
	checkTyped(t, sliceDir, true, []typedFixture{{"MatrixCopy", graph(19, 19, 2, 2)}})
}

func TestTypedPublishedArrays(t *testing.T) {
	checkTyped(t, structDir, false, []typedFixture{
		{"PublishRecover", graph(2, 2, 1, 1)},
		{"PublishCleanup", graph(2, 2, 1, 1)},
		{"StackRoots", graph(40, 64, 26, 70)},
		{"ReturnMoved", graph(23, 36, 14, 20)},
		{"StackSwapRoots", graph(40, 64, 26, 70)},
		{"StackMixed", graph(40, 64, 26, 70)},
		{"DeepTreeRoots", graph(34, 34, 1, 1)},
		{"StackLastOwner", graph(12, 16, 6, 6)},
		{"StackResult", graph(60, 100, 42, 252)},
		{"StackTreeRoots", graph(84, 144, 62, 924)},
		{"StackPointerCallers", graph(112, 196, 86, 3432)},
		{"StackTupleCallers", graph(112, 196, 86, 3432)},
	})
	// In shared mode, walk the graph once per state. StackSwapRoots
	// alone has over two billion schedules.
	checkTyped(t, structDir, true, []typedFixture{
		{"PublishRecover", graph(4, 4, 1, 1)},
		{"PublishCleanup", graph(6, 6, 1, 1)},
		{"DeepTreeRoots", graph(136, 136, 1, 1)},
		{"ReturnMoved", graph(134, 240, 107, 0)},
		{"StackLastOwner", graph(249, 456, 209, 0)},
		{"StackMixed", graph(399, 744, 347, 0)},
		{"StackPointerCallers", graph(1065, 2040, 977, 0)},
		{"StackResult", graph(519, 976, 459, 0)},
		{"StackRoots", graph(249, 456, 209, 0)},
		{"StackSwapRoots", graph(519, 976, 459, 0)},
		{"StackTreeRoots", graph(1024, 1960, 938, 0)},
		{"StackTupleCallers", graph(1359, 2616, 1259, 0)},
	})
}

func TestTypedSliceHeaders(t *testing.T) {
	rejectTyped(t, "internal/compilertest/indexmem", "ClearSharedPointer")
	checkTyped(t, sliceDir, false, []typedFixture{{"Rebind", graph(75, 112, 47, 80)}})
	checkTyped(t, sliceDir, true, []typedFixture{{"Rebind", graph(5266, 9100, 3932, 0)}})
	for _, shared := range []bool{false, true} {
		bad := machineChecks{graph: &fixtureargs.Graph{Paths: 2, Panics: 1}}
		checkTyped(t, structDir, shared, []typedFixture{{"BadReboundIndex", bad}})
		checkTyped(t, "internal/compilertest/indexmem", shared, []typedFixture{
			{"MakeBounds", machineChecks{graph: &fixtureargs.Graph{Paths: 4, Panics: 2}}},
			{"RangeBounds", machineChecks{graph: &fixtureargs.Graph{Paths: 6, Panics: 4}}},
			{"UnsignedBound", bad},
		})
	}
	const dir = "internal/compilertest/indexmem"
	checkTyped(t, dir, true, []typedFixture{
		{"Replace", graph(49, 77, 31, 210)},
		{"Shift", graph(49, 77, 31, 210)},
		{"Returned", graph(78, 132, 58, 825)},
	})
	checkTyped(t, dir, false, []typedFixture{{"Returned", graph(13, 19, 8, 9)}})
}

func TestTypedGrowth(t *testing.T) {
	checkTyped(t, structDir, false, []typedFixture{{"ReturnElement", graph(3, 4, 2, 2)}, {"RebindElement", graph(8, 8, 3, 3)}})
	checkTyped(t, structDir, true, []typedFixture{{"ReturnElement", graph(11, 12, 2, 2)}, {"RebindElement", graph(71, 109, 42, 715)}})
	checkTyped(t, sliceDir, false, []typedFixture{
		{"Overlap", graph(7, 7, 2, 2)}, {"Chain", graph(3, 3, 1, 1)},
		{"Publish", graph(63, 84, 33, 80)},
		{"Replace", graph(83, 132, 57, 280)},
		{"Fork", graph(8, 8, 3, 3)},
		{"Exchange", graph(405, 728, 353, 2240)}, {"Boundary", graph(14, 18, 6, 6)},
		{"Grow", graph(75, 120, 53, 280)}, {"Capture", graph(74, 120, 53, 280)},
		{"Identity", graph(5, 5, 2, 2)},
	})
	checkTyped(t, sliceDir, true, []typedFixture{
		{"Overlap", graph(39, 39, 2, 2)}, {"Chain", graph(20, 20, 1, 1)},
		{"Publish", graph(3681, 6372, 2765, 0)},
		{"Replace", graph(1340, 2330, 1013, 0)},
		{"Fork", graph(30, 30, 3, 3)},
		{"Exchange", graph(14158, 34001, 19900, 0)}, {"Boundary", graph(224, 388, 168, 0)},
		{"Grow", graph(1935, 3380, 1487, 0)}, {"Capture", graph(2803, 5102, 2335, 0)},
		{"Identity", graph(17, 17, 2, 2)},
	})
}

func TestTypedLinkedRecords(t *testing.T) {
	rejectTyped(t, sliceDir, "MapField", "EscapeField")
	checkTyped(t, sliceDir, false, []typedFixture{
		{"Recursive", graph(94, 148, 61, 280)},
		{"Diamond", graph(4, 4, 1, 1)},
		{"Bulk", graph(4, 4, 1, 1)},
		{"ForgetLinks", graph(5, 6, 2, 2)},
		{"Relay", graph(89, 144, 61, 280)},
		{"Deep", graph(4, 4, 1, 1)},
		{"Mutual", graph(15, 24, 10, 20)},
		{"Push", graph(151, 200, 73, 280)},
		{"Drop", graph(3, 3, 1, 1)},
		{"Pop", graph(91, 170, 89, 408)},
		{"SaveField", graph(2, 2, 1, 1)},
	})
	checkTyped(t, sliceDir, true, []typedFixture{
		{"Recursive", graph(1534, 2816, 1301, 0)},
		{"Diamond", graph(23, 23, 1, 1)},
		{"Bulk", graph(27, 27, 1, 1)},
		{"ForgetLinks", graph(23, 24, 2, 2)},
		{"Relay", graph(1989, 3748, 1772, 0)},
		{"Deep", graph(19, 19, 1, 1)},
		{"Mutual", graph(143, 264, 122, 0)},
		{"Push", graph(3182, 5478, 2369, 0)},
		{"Drop", graph(8, 8, 1, 1)},
		{"Pop", graph(1287, 2880, 1609, 0)},
		{"SaveField", graph(4, 4, 1, 1)},
	})
}

func TestTypedArrays(t *testing.T) {
	rejectTyped(t, sliceDir, "ClearObservedSlot")
	checkTyped(t, sliceDir, false, []typedFixture{{"Setup", graph(2, 2, 1, 1)}, {"Links", graph(94, 148, 61, 280)}, {"Wide", graph(8, 12, 5, 6)}})
	checkTyped(t, sliceDir, true, []typedFixture{{"Setup", graph(13, 13, 1, 1)}, {"Links", graph(1218, 2204, 1005, 0)}, {"Wide", graph(29, 49, 21, 126)}})
	checkTyped(t, sliceDir, false, []typedFixture{
		{"SparseAlias", graph(5, 5, 2, 2)}, {"Direct", graph(5, 5, 2, 2)}, {"Offset", graph(3, 3, 1, 1)},
		{"SetupLoop", graph(1, 1, 1, 1)},
		{"AppendPair", graph(7, 7, 4, 4)},
		{"Reassign", graph(1, 1, 1, 1)},
		{"Reinitialize", graph(1, 1, 1, 1)}, {"Observe", graph(3, 4, 2, 2)},
	})
	checkTyped(t, sliceDir, true, []typedFixture{{"Direct", graph(11, 11, 2, 2)}, {"Reassign", graph(4, 4, 1, 1)}})
}

func TestTypedSharedMemory(t *testing.T) {
	checkTyped(t, loopDir, true, []typedFixture{{"capturedHelper", graph(6, 7, 2, 2)}, {"operandOrder", graph(7, 7, 1, 1)}, {"paired", graph(47, 64, 18, 36)}, {"capturedBound", graph(16, 16, 3, 3)}})
	checkTyped(t, structDir, true, []typedFixture{{"ActorCapture", graph(34, 35, 2, 2)}, {"StackWrite", graph(18, 27, 11, 21)}, {"CatchDivision", graph(9, 10, 2, 2)}})
}

func TestTypedMapOperand(t *testing.T) {
	const dir = "internal/compilertest/dynamic"
	checkTyped(t, dir, false, []typedFixture{{"exercise", graph(7, 7, 2, 2)}})
	checkTyped(t, dir, true, []typedFixture{{"exercise", graph(55, 55, 2, 2)}})
}

func TestTypedMaps(t *testing.T) {
	const dir = "internal/compilertest/maps"
	full := graph(1, 1, 1, 1)
	full.graph.CrosscheckSteps = 4096
	checkTyped(t, dir, false, []typedFixture{
		{"Erase", graph(3, 5, 3, 3)}, {"Alias", graph(6, 7, 2, 2)}, {"Merge", graph(8, 12, 6, 6)},
		{"Range", graph(5, 5, 3, 3)}, {"Group", graph(26, 54, 29, 90)},
		{"Repeated", graph(1, 1, 1, 1)}, {"LocalRange", graph(8, 12, 5, 6)}, {"LocalDead", graph(3, 4, 2, 2)},
		{"Nested", graph(8, 12, 5, 6)}, {"FullTable", full},
		{"Forward", graph(3, 3, 1, 1)}, {"Totals", graph(7, 7, 1, 1)},
		{"Borrow", graph(5, 5, 2, 2)}, {"Missing", graph(1, 1, 1, 1)},
	})
	checkTyped(t, dir, true, []typedFixture{
		{"Alias", graph(21, 22, 2, 2)}, {"Merge", graph(30, 57, 29, 90)}, {"Range", graph(13, 13, 3, 3)},
	})
}

// A contract inserts local Go stubs. Their bodies are inert outside
// the model, so emitting them as helpers would erase the precondition.

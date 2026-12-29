package schedtest

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// TestCompiledTransitionAllocs measures the generated machine alone.
// Search allocates its own work queues, path and visited table.
func TestCompiledTransitionAllocs(t *testing.T) {
	if os.Getenv("SCHEDTEST_STUDY_ALLOCS") == "" {
		t.Skip("set SCHEDTEST_STUDY_ALLOCS to measure compiled transitions")
	}
	check := func(dir, setup string, steps int) {
		t.Run(setup, func(t *testing.T) {
			fn := loadTestPackage(t, dir).Func(setup)
			code, err := compileFixedSetup(fn)
			if err != nil {
				t.Fatal(err)
			}
			checkTransitionAllocs(t, dir, code, len(fn.Params), steps)
		})
	}
	check("examples/race", "PageHits", 2804)
	check("examples/indexed", "Latency", 2994)
	check("examples/rowbuffer", "transferFixed", 4332)
	for _, tc := range []struct {
		pkg, setup string
		steps      int
	}{
		{"structcase", "WrappedCallback", 9},
		{"structcase", "RebindElement", 8},
		{"lanes", "PeerOffset", 112},
		{"selectcase", "DeferredHelper", 18},
		{"selectcase", "AtomicClose", 26},
		{"caseinput", "Drain", 18},
		{"selectcase", "Initial", 5},
		{"selectcase", "Disabled", 5},
		{"setupcallback", "CapturedLoop", 21},
		{"setupcallback", "PollTwice", 7},
		{"progress", "Responses", 2},
		{"maps", "Alias", 7},
		{"maps", "Nested", 12},
		{"maps", "LocalRange", 12},
		{"maps", "Borrow", 5},
		{"maps", "Totals", 7},
		{"dynamic", "exercise", 7},
		{"clock", "Variable", 104},
		{"clock", "Pending", 110},
		{"clock", "Controlled", 70},
		{"clock", "Ticking", 210},
	} {
		check("internal/ssac/testdata/"+tc.pkg, tc.setup, tc.steps)
	}
}

// Measure the same graph with both layouts. The extra return block
// and saved registers may increase key size, even without allocation.
func TestCompiledFrameAllocs(t *testing.T) {
	if os.Getenv("SCHEDTEST_STUDY_ALLOCS") == "" {
		t.Skip("set SCHEDTEST_STUDY_ALLOCS to compare caller frames")
	}
	pkg := loadTestPackage(t, "internal/ssac/testdata/structcase")
	for _, tc := range []struct {
		name, helper string
		steps        int
	}{
		{"FramedCalls", "pick", 36},
		{"DeferredPair", "deferredPair", 61},
		{"DeferredElement", "deferredElement", 100},
		{"DeferredReceive", "receiveResult", 23},
		{"Recursion", "descend", 75},
		{"DeepSum", "sumDepth", 18},
		{"Trees", "twiceRec", 5},
		{"DeepTree", "twiceRec", 66},
		{"StackTreeChoice", "foldTree", 68},
		{"StackTreeRoots", "treeEnds", 144},
		{"SilentTree", "silentChild", 13},
		{"SilentRoot", "silentRoot", 7},
		{"MixedExitDepths", "mixedExit", 63},
		{"ChosenExit", "chooseExit", 34},
		{"DeepTreeRoots", "treeEnds", 34},
		{"PointerDepth", "rotateDepth", 116},
		{"PointerResults", "crossDepth", 38},
		{"StackTreePrivate", "consumeTree", 3},
		{"StackRoots", "addDepth", 64},
		{"StackSwapRoots", "swapElements", 64},
		{"StackPrivate", "privateDepth", 10},
		{"StackMixed", "privateDepth", 64},
		{"StackResult", "resultDepth", 100},
		{"StackCallers", "sumDepth", 97},
		{"StackZeroFirst", "sumDepth", 6},
		{"StackZeroSecond", "sumDepth", 6},
		{"StackPointerCallers", "resultDepth", 196},
		{"StackPrivateCallers", "resultDepth", 7},
		{"StackChoice", "sumDepth", 18},
		{"StackTupleCallers", "tupleDepth", 196},
		{"StackDiscardTuple", "tupleDepth", 7},
		{"Multi", "double", 23},
		{"Records", "forward", 14},
		{"FrameAddresses", "orderElements", 9},
		{"ReturnElement", "pausedElement", 4},
		{"ReturnMoved", "pausedElement", 36},
		{"ViewCallbacks", "pausedElement", 122},
		{"LocalClosures", "pausedElement", 104},
		{"FreshCells", "freshCell", 9},
		{"PublishCell", "freshCell", 28},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fn := pkg.Func(tc.name)
			t.Run("inline", func(t *testing.T) {
				src, err := compileFixedSetup(fn)
				if err != nil {
					t.Fatal(err)
				}
				checkTransitionAllocs(t, "internal/ssac/testdata/structcase", src, len(fn.Params), tc.steps)
			})
			t.Run("explicit", func(t *testing.T) {
				src := frameCode(t, fn, pkg.Func(tc.helper))
				checkTransitionAllocs(t, "internal/ssac/testdata/structcase", src, len(fn.Params), tc.steps)
			})
		})
	}
}

func checkTransitionAllocs(t *testing.T, dir string, code []byte, params, steps int) {
	t.Helper()
	pkg := filepath.Base(dir)
	body, err := os.ReadFile("internal/ssac/testdata/fixed/transitions.txt")
	if err != nil {
		t.Fatal(err)
	}
	if params == 1 {
		code = append(code, "\nfunc initialSSA()(st.Machine[worldSSA],error){return machineSSA(),nil}\n"...)
	} else {
		code = append(code, "\nfunc initialSSA()(st.Machine[worldSSA],error){return machineSSA(&input{Count:1,Limit:100})}\n"...)
	}
	code = fmt.Appendf(code, "const stepsSSA=%d\n", steps)
	tmp := filepath.Join(t.TempDir(), "transitions.go")
	writeTestFile(t, tmp, append([]byte("package "+pkg+"\n"), body...))
	dest, err := filepath.Abs(filepath.Join(dir, "transitions_ssa_test.go"))
	if err != nil {
		t.Fatal(err)
	}
	over := map[string]string{dest: tmp}

	bin := buildMachineTest(t, dir, code, over)
	t.Log(runTestCommand(t, dir, bin, "-test.run=^TestTransitions$", "-test.v"))
}

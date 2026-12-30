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
		check("internal/compilertest/"+tc.pkg, tc.setup, tc.steps)
	}
}

func checkTransitionAllocs(t *testing.T, dir string, code []byte, params, steps int) {
	t.Helper()
	pkg := filepath.Base(dir)
	if params == 1 {
		code = append(code, "\nfunc initialSSA()(st.Machine[worldSSA],error){return machineSSA(),nil}\n"...)
	} else {
		code = append(code, "\nfunc initialSSA()(st.Machine[worldSSA],error){return machineSSA(&input{Count:1,Limit:100})}\n"...)
	}
	src := fmt.Sprintf(`package %s
import (
 "testing"
 "github.com/loov/schedtest/internal/fixturetest"
)
func TestTransitions(t *testing.T){fixturetest.Transitions(t,initialSSA,%d)}
`, pkg, steps)
	over := map[string]string{}
	addFixtureSource(t, dir, over, "transitions", []byte(src))
	bin := buildMachineTest(t, dir, code, over)
	t.Log(requireTest(t, dir, bin, "TestTransitions"))
}

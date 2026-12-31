package schedtest

import (
	"go/token"
	"path/filepath"
	"sync"
	"testing"

	"github.com/loov/schedtest/internal/gosource"
	"github.com/loov/schedtest/internal/modelruntime"
	"golang.org/x/tools/go/ssa"
)

// Machines can share the registers live at a call, but the operation
// and the first snapshot at that call belong to the machine.
func TestSharedFunctionLayout(t *testing.T) {
	pkg := layoutPackage(t, "*p")
	fn, pause := pkg.Func("run"), pkg.Func("pause")
	var runs [8]*function
	var wg sync.WaitGroup
	for i := range runs {
		wg.Go(func() {
			g := &managedGraph{analysis: analysis{functions: []*ssa.Function{fn}}}
			if i%2 == 0 {
				g.analysis.yields = map[*ssa.Function]bool{pause: true}
			}
			f := &g.program(programKey{}).newFunctions()[0]
			f.keep[0] = &registerLayout{baseID: int64(i)}
			runs[i] = f
		})
	}
	wg.Wait()
	first := runs[0]
	for i, f := range runs {
		if &first.code[0] != &f.code[0] || &first.live[0] != &f.live[0] {
			t.Fatal("duplicate layout")
		}
		if (f.ops[0].op == intrinsics["runtime.Gosched"]) != (i%2 == 0) || f.keep[0].baseID != int64(i) {
			t.Errorf("machine %d got another machine's binding or snapshot", i)
		}
	}
	ref := (&programBuilder{compiledProgram: &compiledProgram{reference: true}}).layout(fn)
	if &ref.code[0] == &first.code[0] {
		t.Fatal("reference reused the optimized layout")
	}
	edited := (&programBuilder{compiledProgram: new(compiledProgram)}).layout(layoutPackage(t, "0").Func("run"))
	if len(edited.code) >= len(first.code) {
		t.Fatal("overlay retained the original load")
	}

	// A folded global initializer omits the store only in that machine.
	init := pkg.Func("init")
	p := &programBuilder{compiledProgram: &compiledProgram{analysis: analysis{pkgInit: init}}}
	full := p.layout(init)
	for _, ins := range full.code {
		if store, ok := ins.(*ssa.Store); ok && store.Addr == pkg.Var("global") {
			p.preinitialized = map[ssa.Instruction]bool{ins: true}
		}
	}
	if len(p.layout(init).code) != len(full.code)-1 {
		t.Fatal("reused the unfiltered initializer")
	}
}

func layoutPackage(t *testing.T, expr string) *ssa.Package {
	t.Helper()
	meta, err := gosource.List("internal/modeltest")
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(meta.Dir, "layout.go")
	src := "package modeltest\nvar global = 1\nfunc pause() {}\nfunc run(p *int) int { pause(); return " + expr + " }\nfunc cleanup(ch chan int) { defer close(ch) }"
	pkg, err := loadOverlay(meta, []string{file}, map[string][]byte{file: []byte(src)})
	if err != nil {
		t.Fatal(err)
	}
	programScopes.Store(pkg.Prog, newScopes(pkg.Prog))
	t.Cleanup(func() { programScopes.Delete(pkg.Prog) })
	return pkg
}

// A cached binding belongs to a particular generated block table.
// A second table must still check that every block was emitted.
func TestFrameTemplate(t *testing.T) {
	pkg := layoutPackage(t, "*p + 3")
	fn, pause, cleanup := pkg.Func("run"), pkg.Func("pause"), pkg.Func("cleanup")
	blocks := make(map[uint64]compiledBlock)
	for _, body := range []*ssa.Function{fn, cleanup} {
		for code := (&programBuilder{compiledProgram: new(compiledProgram)}).layout(body).code; len(code) > 0; {
			shape, n, err := frameShape(code)
			if err != nil {
				t.Fatal(err)
			}
			blocks[shape.Key()] = func(*executor, *frame, int) bool { return false }
			code = code[n:]
		}
	}
	lookup := blockLookup(blocks)
	graph := &managedGraph{analysis: analysis{functions: []*ssa.Function{fn}}}
	key := programKey{blocks: &lookup}
	var runs [8]*function
	var wg sync.WaitGroup
	for i := range runs {
		wg.Go(func() {
			mode := key
			mode.shared = i%2 == 0
			runs[i] = &graph.program(mode).newFunctions()[0]
		})
	}
	wg.Wait()
	first := runs[0]
	for i, other := range runs {
		if i == 0 {
			continue
		}
		if &first.ops[0] != &other.ops[0] || &first.keep[0] == &other.keep[0] {
			t.Fatal("expected shared operations and private saved registers")
		}
		if (first.functionCode == other.functionCode) != (i%2 == 0) {
			t.Fatal("compiled program crossed scheduling modes or was bound twice")
		}
	}

	// Neither a successful lookup in another table nor a prior failed bind
	// can supply a partially compiled program.
	empty := compiledBlocks(func(uint64) compiledBlock { return nil })
	for range 2 {
		if withinLimits(func() { graph.program(programKey{blocks: &empty}) }) {
			t.Fatal("accepted a missing block")
		}
	}
	yield := &managedGraph{analysis: analysis{functions: []*ssa.Function{fn}, yields: map[*ssa.Function]bool{pause: true}}}
	if yield.program(key).funcs[fn].ops[0].op != intrinsics["runtime.Gosched"] || first.ops[0].op != nil {
		t.Fatal("reused the wrong call binding")
	}
	reject := &managedGraph{analysis: analysis{functions: []*ssa.Function{fn}, reject: map[*ssa.Function]string{pause: "unsupported"}}}
	if reject.program(key).funcs[fn].ops[0].op != rejected {
		t.Fatal("lost a rejection")
	}
	if graph.program(programKey{blocks: &lookup, reference: true}).funcs[fn].ops[0].direct {
		t.Fatal("reference used the optimized call")
	}
	// The same deferred operation can occupy a different index.
	for n := range 2 {
		b := programBuilder{compiledProgram: &compiledProgram{compiledBlocks: &lookup, deferred: make([]deferredOperation, n)}}
		f := &functionCode{functionLayout: b.layout(cleanup)}
		b.bindFunction(f)
		if len(b.deferred) != n+1 || f.ops[0].deferred != int64(n+1) {
			t.Fatal("reused a deferred operation index")
		}
	}
}

func TestLivenessBudget(t *testing.T) {
	// 24,000 slots at 24,000 program points need more than 64 MiB
	// even before accounting for the slice headers.
	const n = 24000
	f := functionLayout{
		fn:    &ssa.Function{Prog: ssa.NewProgram(token.NewFileSet(), 0)},
		slots: make(map[ssa.Value]int, n),
		code:  make([]ssa.Instruction, n),
	}
	for i := range n {
		f.slots[new(ssa.Parameter)] = i
	}
	defer func() {
		if v := recover(); v == nil {
			t.Error("accepted oversized liveness table")
		} else if _, ok := v.(modelruntime.Limitation); !ok {
			panic(v)
		}
		if f.live != nil {
			t.Error("allocated table before checking size")
		}
	}()
	f.liveness()
}

// Both public packages name the same scheduler handles. Keep these cases
// tied to the actual Go declarations when their implementation moves.
func TestScenarioHandleLayout(t *testing.T) {
	pkg := globalsPackage(t, `package modeltest
import (
	"github.com/loov/schedtest"
	"github.com/loov/schedtest/native"
)
type Worker = schedtest.Actor
func handles(schedtest.Scenario, native.Scenario, Worker, native.Actor, native.Scheduler) {}
`)
	params := pkg.Func("handles").Signature.Params()
	for i, want := range []traceKind{traceHandle, traceHandle, traceHandle, traceHandle, traceScalar} {
		typ := params.At(i).Type()
		if got, ok := specialKind(typ); !ok || got != want {
			t.Errorf("%s has trace kind %v, recognized %v, want %v", typ, got, ok, want)
		}
	}
}

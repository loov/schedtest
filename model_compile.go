package schedtest

import (
	"cmp"
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"

	"github.com/loov/schedtest/internal/compiler/flow"
	"golang.org/x/tools/go/ssa"
)

type modeCheck func(cfg ModelConfig, scenario, input any, linear bool, prepare func(bool) Machine[ModelState]) error

var errMissingBoundary = fmt.Errorf("schedtest: use Run or RunBenchmark around the model call")

type terminalCheck func(Machine[ModelState], bool) func(ModelState) error

// Every invocation supplies its own input and budgets, even when it
// shares the scenario and generated code with another machine.
type executionConfig struct {
	depthLimit, stepLimit int
	heapLimit             int64
	children              int
	reusePools            bool
	input                 reflect.Value
	historyTypes          []reflect.Type
}

type modelBinding struct {
	graph  *managedGraph
	blocks *compiledBlocks
	shared bool
	executionConfig
}

func (cfg ModelConfig) prepareMachine(scenario, input any, compiled *compiledRoot, check modeCheck, terminal terminalCheck, history ...reflect.Type) (machine Machine[ModelState], err error) {
	if compiled == nil || compiled.code == nil || *compiled.code == nil {
		return machine, errMissingBoundary
	}
	if err := checkPanicNil(); err != nil {
		return machine, err
	}
	defer func() {
		switch e := recover().(type) {
		case nil:
		case limitation:
			err = Limitation("model: " + string(e))
		default:
			err = fmt.Errorf("model: %v", e)
		}
	}()
	if cfg.Mode > ModelCompare {
		return machine, fmt.Errorf("model: unknown mode %d", cfg.Mode)
	}
	if err := cfg.validateLimits(); err != nil {
		return machine, err
	}
	graph, err := compiled.graph(cfg)
	if err != nil {
		return machine, err
	}
	run := executionConfig{
		depthLimit:   cmp.Or(cfg.MaxCallDepth, maxCallDepth),
		stepLimit:    cmp.Or(cfg.MaxInstructions, instructionLimit),
		heapLimit:    cmp.Or(cfg.MaxHeapWords, int64(maxWords)),
		reusePools:   cfg.ReusePools,
		input:        reflect.ValueOf(input),
		historyTypes: history,
	}
	if graph.analysis.spawns {
		run.children = cmp.Or(cfg.Goroutines, 8)
	}
	for _, t := range history {
		historyWidth(t)
	}
	binding := modelBinding{graph: graph, blocks: compiled.code, shared: cfg.SharedMemory, executionConfig: run}
	machine = binding.build(cfg.Mode, terminal)
	// Machines without reductions still need the original hooks for
	// ReplayNative, including a linear history's terminal check.
	if machine.built == nil {
		original := machine
		machine.built = &original
	}
	if check != nil {
		err = check(cfg, scenario, input, len(history) != 0, func(shared bool) Machine[ModelState] {
			// Crosscheck can also schedule memory accesses in the same source graph.
			checked := binding
			checked.shared = checked.shared || shared
			return checked.build(cfg.Mode, terminal)
		})
	}
	return machine, err
}

func overlayLines(dir string, overlay map[string][]byte) map[string][]string {
	if len(overlay) == 0 {
		return nil
	}
	lines := make(map[string][]string, len(overlay))
	for name, src := range overlay {
		lines[overlayPath(dir, name)] = strings.Split(string(src), "\n")
	}
	return lines
}

func checkSetupForm(fn *runtime.Func) error {
	if fn == nil {
		return fmt.Errorf("model: missing scenario")
	}
	// The runtime names a method value T.m-fm and an instance f[...], at
	// positions that do not lead to the source.
	for suffix, form := range map[string]string{"-fm": "method value", "[...]": "generic function"} {
		if strings.HasSuffix(fn.Name(), suffix) {
			return fmt.Errorf("model: scenario setup is a %s, %s (call it from a function literal)", form, fn.Name())
		}
	}
	return nil
}

func checkSetupBindings(root *ssa.Function) error {
	// The binary does not record which instance built a literal, so its
	// source still has the type parameters of the functions around it.
	if uninstantiated(root) {
		pos := root.Prog.Fset.Position(root.Pos())
		outer := root
		for outer.Parent() != nil {
			outer = outer.Parent()
		}
		return fmt.Errorf("model: %s:%d: scenario literal inside %s, whose type arguments the model cannot see (move the literal to a function without type parameters and call generic code from it)", filepath.Base(pos.Filename), pos.Line, outer.RelString(root.Pkg.Pkg))
	}
	for _, free := range root.FreeVars {
		if testHandle(free.Type()) {
			continue
		}
		return fmt.Errorf("model: move captured variable %s into scenario setup", free.Name())
	}
	return nil
}

// uninstantiated reports whether fn, or a function around it, has type
// parameters without type arguments. Literals share those of their parent.
func uninstantiated(fn *ssa.Function) bool {
	return fn.TypeParams().Len() != len(fn.TypeArgs())
}

// startDir is the directory the test binary started in, before a test
// could change it. With -trimpath, source paths resolve from here.
var startDir = func() string {
	dir, err := os.Getwd()
	if err != nil {
		return "."
	}
	return dir
}()

// trimmedPackage returns the import path of a source file reported under
// -trimpath, dropping the version from a module@version prefix.
func trimmedPackage(source string) string {
	dir := path.Dir(filepath.ToSlash(source))
	if at := strings.IndexByte(dir, '@'); at >= 0 {
		rest := dir[at:]
		if slash := strings.IndexByte(rest, '/'); slash >= 0 {
			return dir[:at] + rest[slash:]
		}
		return dir[:at]
	}
	return dir
}

// matchingMethod resolves the receiver declaration in a second load of
// the package. A promoted method belongs to a different declaration.
func matchingMethod(fn *ssa.Function, pkg *ssa.Package) *types.Func {
	t := types.Unalias(fn.Signature.Recv().Type())
	if ptr, ok := t.(*types.Pointer); ok {
		t = types.Unalias(ptr.Elem())
	}
	named, ok := t.(*types.Named)
	if !ok {
		return nil
	}
	owner, ok := pkg.Pkg.Scope().Lookup(named.Obj().Name()).(*types.TypeName)
	if !ok || owner.IsAlias() {
		return nil
	}
	obj, index, _ := types.LookupFieldOrMethod(owner.Type(), true, pkg.Pkg, fn.Name())
	if len(index) != 1 {
		return nil
	}
	method, _ := obj.(*types.Func)
	return method
}

type scenarioOffset struct {
	file   string
	offset int
}

func offsetOf(fn *ssa.Function) scenarioOffset {
	pos := fn.Prog.Fset.PositionFor(fn.Pos(), false)
	return scenarioOffset{pos.Filename, pos.Offset}
}

func scenarioOffsets(pkg *ssa.Package) map[scenarioOffset]*ssa.Function {
	index := make(map[scenarioOffset]*ssa.Function)
	visitScenarios(pkg, func(fn *ssa.Function) {
		site := offsetOf(fn)
		if _, exists := index[site]; exists {
			// A physical position must identify a single declaration.
			fn = nil
		}
		index[site] = fn
	})
	return index
}

func scenarioPointer(t types.Type) bool {
	ptr, ok := types.Unalias(t).(*types.Pointer)
	return ok && isSpecial(ptr.Elem(), "github.com/loov/schedtest", "Scenario")
}

// visitScenarios visits functions and methods that take a Scenario first,
// including nested literals.
func visitScenarios(pkg *ssa.Package, yield func(*ssa.Function)) {
	var visit func(*ssa.Function)
	visit = func(fn *ssa.Function) {
		for _, child := range fn.AnonFuncs {
			visit(child)
		}
		if len(fn.Params) != 0 && scenarioPointer(fn.Params[0].Type()) {
			yield(fn)
		}
	}
	for _, member := range pkg.Members {
		switch member := member.(type) {
		case *ssa.Function:
			visit(member)
		case *ssa.Type:
			if named, ok := member.Type().(*types.Named); ok {
				for method := range named.Methods() {
					if fn := pkg.Prog.FuncValue(method); fn != nil {
						visit(fn)
					}
				}
			}
		}
	}
}

// operands caches the parts of an instruction that depend only on its Go types
// and SSA operands.
type operands struct {
	unusedClosure       bool
	direct              bool      // x and y address registers or literals in a managed frame
	bound               opcode    // operation selected when binding a managed frame
	rangeResume         bool      // reads the jump variable after a normal iterator return
	early               token.Pos // set for an early copy of an operand, see flow.Order
	inputs              []registerInput
	op                  *intrinsic // what a call runs, or nil
	entry               uint8      // resume offset in the generated block
	gap                 gapRule    // of op, or what directiveParks says for the start of a directive
	basic               uint8      // result kind of a bound narrow integer operation
	locks               bool       // the directive that starts here may take a lock, see waitLock
	deferred            int64      // of a defer statement with an op, its place in compiledProgram.deferred plus one
	dst                 int
	x, y                int32
	offset, size, total int64
}

// functionLayout holds the immutable part of a function. Its instruction
// order determines the register numbers, source names and live sets.
type functionLayout struct {
	fn       *ssa.Function
	code     []ssa.Instruction
	live     [][]uint64
	names    []string
	types    []types.Type
	slots    map[ssa.Value]int
	start    map[*ssa.BasicBlock]int
	copies   map[ssa.Instruction]ssa.Instruction // see flow.Order
	opened   map[ssa.Instruction]token.Pos
	unshared bool // loads and stores do not park, see libraryStep
}

// functionCode contains only immutable instructions and register numbers.
type functionCode struct {
	functionLayout
	frameTemplate
	id int64
}

// A function pairs shared code with the saved registers for one execution.
type function struct {
	*functionCode
	keep []*registerLayout
}

// deferredOperation is an operation that a defer statement calls, with the
// types of its operands, which the collector needs to find references.
type deferredOperation struct {
	op       *intrinsic
	operands []types.Type
}

// deferOperation returns the place of a deferred operation in compiledProgram.deferred
// plus one. Calls with the same types share it, so that where the program
// deferred a call does not tell two states apart.
func (p *programBuilder) deferOperation(op *intrinsic, c *ssa.CallCommon) int64 {
	d := deferredOperation{op: op}
	if op.has(takesCallee) {
		d.operands = append(d.operands, c.Value.Type())
	}
	for _, x := range c.Args {
		d.operands = append(d.operands, x.Type())
	}
	i := slices.IndexFunc(p.deferred, func(old deferredOperation) bool {
		return old.op == op && slices.EqualFunc(old.operands, d.operands, types.Identical)
	})
	if i < 0 {
		i = len(p.deferred)
		p.deferred = append(p.deferred, d)
	}
	return int64(i + 1)
}

// go/ssa passes the yield closure to the iterator, then loads its
// first capture to dispatch any branch out of the loop.
func resumesRange(prev ssa.Instruction, load *ssa.UnOp) bool {
	call, ok := prev.(*ssa.Call)
	if !ok || call.Pos().IsValid() || len(call.Call.Args) != 1 {
		return false
	}
	c, ok := call.Call.Args[0].(*ssa.MakeClosure)
	if !ok || len(c.Bindings) == 0 || c.Bindings[0] != load.X {
		return false
	}
	_, yield := c.Fn.(*ssa.Function).Syntax().(*ast.RangeStmt)
	return yield
}

// blankField reports whether addr points into a blank field of a struct
// literal. SSA emits stores even for the parts of a nested literal.
func blankField(addr ssa.Value) bool {
	for {
		switch a := addr.(type) {
		case *ssa.FieldAddr:
			t := a.X.Type().Underlying().(*types.Pointer).Elem()
			if t.Underlying().(*types.Struct).Field(a.Field).Name() == "_" {
				return true
			}
			addr = a.X
		case *ssa.IndexAddr:
			addr = a.X
		default:
			return false
		}
	}
}

// function looks up a call target before replacement.
func (p *modelExecution) function(fn *ssa.Function) *function {
	return p.compiledFunction(p.resolveFunction(fn))
}

func (p *analysis) resolveFunction(fn *ssa.Function) *ssa.Function {
	if impl := p.replacements[fn]; impl != nil {
		return impl
	}
	return fn
}

// compiledFunction takes a target that already accounts for Replace.
// A replacement may itself be replaced at a different call site.
func (p *modelExecution) compiledFunction(fn *ssa.Function) *function {
	code := p.funcs[fn]
	if code == nil {
		panic(limitation(fmt.Sprintf("%s: missing compiled function %s", fn.Prog.Fset.Position(fn.Pos()), fn)))
	}
	return &p.list[code.id]
}

// callOperation is the operation that replaces the call after resolving
// the source configuration. Both the lane scan and the executable must
// see the same operation. A configured replacement runs its own body.
func (a *analysis) callOperation(c *ssa.CallCommon) *intrinsic {
	fn := c.StaticCallee()
	switch {
	case a.reject[fn] != "":
		return rejected
	case a.yields[fn]:
		return intrinsics["runtime.Gosched"]
	case a.replacements[fn] != nil:
		return nil
	}
	op := operationOf(c)
	if op != nil && len(c.Args) > len(words{}) {
		panic(limitation("internal error: too many operands for " + op.name))
	}
	return op
}

// describe resolves the operation and checks storage widths in both
// compiler and child. Only the child binds registers and program IDs.
func (op *operands) describe(a *analysis, ins ssa.Instruction) {
	switch i := ins.(type) {
	case ssa.CallInstruction:
		op.op = a.callOperation(i.Common())
	case *ssa.Alloc:
		op.size = width(i.Type().Underlying().(*types.Pointer).Elem())
	case *ssa.UnOp:
		if i.Op == token.MUL {
			op.size = width(i.Type())
		}
	case *ssa.Store:
		op.size = width(i.Val.Type())
	case *ssa.FieldAddr:
		elem := i.X.Type().Underlying().(*types.Pointer).Elem()
		st := elem.Underlying().(*types.Struct)
		op.offset = offset(st, i.Field)
	case *ssa.Field:
		op.offset = offset(i.X.Type().Underlying().(*types.Struct), i.Field)
		op.size, op.total = width(i.Type()), width(i.X.Type())
	case *ssa.Index:
		op.size, op.total = width(i.Type()), width(i.X.Type())
	}
}

func (p *programBuilder) bindFunction(f *functionCode) {
	templates := p.frameTemplates(f.fn)
	key := frameKey{f.fn, p.compiledBlocks}
	if templates != nil {
		if code, ok := templates.Load(key); ok {
			f.frameTemplate = code.(frameTemplate)
			return
		}
	}
	f.ops = make([]operands, len(f.code))
	var frameWords int64
	for pc, ins := range f.code {
		op := &f.ops[pc]
		if v, ok := ins.(ssa.Value); ok {
			op.dst = f.slots[v]
		}
		op.early = f.opened[ins]
		op.describe(&p.analysis, ins)
		switch i := ins.(type) {
		case ssa.CallInstruction:
			if op.op != nil {
				op.gap = op.op.gap
			}
			if _, ok := i.(*ssa.Defer); ok && op.op != nil {
				templates = nil // index in this program's deferred operations
				op.deferred = p.deferOperation(op.op, i.Common())
			}
			if op.op.startsDirective() {
				templates = nil // depends on the reachable call graph
				parks, locks := p.directiveParks(i)
				if parks {
					op.gap = gapBefore
				}
				op.locks = locks
			}
		case *ssa.MakeClosure:
			op.unusedClosure = p.unusedClosures[i]
		case *ssa.Alloc:
			if !i.Heap {
				// A local Alloc names one variable per call, so each
				// gets a fixed slot after the frame's base.
				op.offset = frameWords
				frameWords += op.size
			}
		case *ssa.UnOp:
			if i.Op == token.MUL && pc > 0 {
				op.rangeResume = resumesRange(f.code[pc-1], i)
			}
		}
	}
	if !p.reference {
		p.cacheInputs(f)
	}
	if p.compiledBlocks != nil {
		p.compiledBlocks.bind(f)
		if templates != nil {
			code, _ := templates.LoadOrStore(key, f.frameTemplate)
			f.frameTemplate = code.(frameTemplate)
		}
	}
}

// layout shares source analysis between machines built from the same
// SSA program. Package initialization can omit different instructions
// after planArray and importInit. Keep it and the reference run private.
func (p *programBuilder) layout(fn *ssa.Function) functionLayout {
	if fn == p.pkgInit {
		return buildLayout(fn, &p.analysis)
	}
	shared, ok := programScopes.Load(fn.Prog)
	if !ok || p.reference {
		return buildLayout(fn, nil)
	}
	layouts := &shared.(*scopes).layouts
	if cached, ok := layouts.Load(fn); ok {
		return cached.(functionLayout)
	}
	// Publish only complete layouts, even if two machines race to
	// compile the same function.
	layout, _ := layouts.LoadOrStore(fn, buildLayout(fn, nil))
	return layout.(functionLayout)
}

func buildLayout(fn *ssa.Function, init *analysis) functionLayout {
	f := functionLayout{
		fn:       fn,
		slots:    map[ssa.Value]int{},
		start:    map[*ssa.BasicBlock]int{},
		unshared: libraryStep(fn),
	}
	for _, v := range fn.FreeVars {
		f.slots[v] = len(f.slots)
	}
	for _, v := range fn.Params {
		f.slots[v] = len(f.slots)
	}
	f.orderCode(init)
	f.types = make([]types.Type, len(f.slots))
	for value, i := range f.slots {
		f.types[i] = value.Type()
		if _, ok := value.(*ssa.Range); ok {
			f.types[i] = opaque
		}
	}
	f.sourceNames()
	f.liveness()
	return f
}

// orderCode also serves frame discovery. It needs the same code positions
// as the child, but no register slots or branch targets.
func (f *functionLayout) orderCode(init *analysis) {
	fn := f.fn
	if len(fn.Blocks) == 0 {
		panic(limitation("unsupported external call " + fn.String()))
	}
	appends, order := orderMapAppends(fn), orderOperands(fn)
	emit := func(ins ssa.Instruction) {
		f.code = appends.emit(f.code, ins)
		if v, ok := ins.(ssa.Value); ok && f.slots != nil {
			f.slots[v] = len(f.slots)
		}
	}
	if order != nil {
		f.copies, f.opened = order.Copies, order.Opened
	}
	skip := func(ins ssa.Instruction) bool {
		if init != nil && fn == init.pkgInit && (init.importInit(fn, ins) || init.preinitialized[ins]) {
			return true
		}
		// Evaluate blank initializers for their side effects, but keep
		// the words zero in comparisons, boxes and map keys.
		store, ok := ins.(*ssa.Store)
		return ok && blankField(store.Addr)
	}
	for _, block := range fn.Blocks {
		if f.start != nil {
			f.start[block] = len(f.code)
		}
		order.EmitBlock(block, skip, emit)
	}
}

// orderOperands returns nil if every operand of fn can stay where it is.
func orderOperands(fn *ssa.Function) *flow.Order {
	order, err := tryOrderOperands(fn)
	if err != nil {
		panic(limitation(err.Error()))
	}
	return order
}

func tryOrderOperands(fn *ssa.Function) (*flow.Order, error) {
	// The order and its synthetic instructions depend only on this SSA
	// body. Per-machine filtering and register binding happen later.
	shared, ok := programScopes.Load(fn.Prog)
	if !ok {
		return computeOperandOrder(fn)
	}
	orders := &shared.(*scopes).operands
	if order, ok := orders.Load(fn); ok {
		return order.(*flow.Order), nil
	}
	computed, err := computeOperandOrder(fn)
	if err != nil {
		return nil, err
	}
	order, _ := orders.LoadOrStore(fn, computed)
	return order.(*flow.Order), nil
}

func computeOperandOrder(fn *ssa.Function) (*flow.Order, error) {
	// The library models are written for the order of go/ssa.
	outer := fn
	for outer.Parent() != nil {
		outer = outer.Parent()
	}
	if orig := outer.Origin(); orig != nil {
		outer = orig
	}
	if outer.Pkg == nil || outer.Pkg.Pkg.Path() == libModelPath {
		return nil, nil
	}
	return flow.OrderOperands(fn, needsGoEquality)
}

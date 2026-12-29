package schedtest

import (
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
	"sync"

	"github.com/loov/schedtest/internal/gosource"
	"golang.org/x/tools/go/ssa"
)

// crossCheck compares the search modes on a scenario that compiled. Only a
// build with the tag crosscheck sets it, see crosscheck.go.
var crossCheck modeCheck

type modeCheck func(cfg ModelConfig, scenario, input any, linear bool, prepare func(bool) Machine[ModelState]) error

// compile builds the machine for a scenario.
func (cfg ModelConfig) compile(scenario, input any) (Machine[ModelState], error) {
	return cfg.prepare(scenario, input, crossCheck, nil)
}

type terminalCheck func(Machine[ModelState], bool) func(ModelState) error

// prepare builds the selected machine from a scenario, its input and any
// operation history types. A linear check also applies to crosscheck runs.
func (cfg ModelConfig) prepare(scenario, input any, check modeCheck, terminal terminalCheck, history ...reflect.Type) (machine Machine[ModelState], err error) {
	if compiledSetup != nil {
		if len(history) == 0 {
			return machine, fmt.Errorf("schedtest: missing compiled scenario registration")
		}
		return compiledSetup(cfg, scenario, &compiledCase{value: input, history: history, terminal: terminal})
	}
	return cfg.prepareMachine(scenario, input, nil, check, terminal, history...)
}

// A source variant can move the declaration or its containing function.
// The builder has already matched it against the host. Use its physical
// position in the selected file, even when a line directive is present.
type compiledRoot struct {
	code   *compiledBlocks
	offset int
}

func (cfg ModelConfig) prepareMachine(scenario, input any, compiled *compiledRoot, check modeCheck, terminal terminalCheck, history ...reflect.Type) (machine Machine[ModelState], err error) {
	if compiledOnly && compiled == nil {
		return machine, fmt.Errorf("schedtest: compiled-only build requires RunTest or RunBenchmark around the model call")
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
	fn := runtime.FuncForPC(reflect.ValueOf(scenario).Pointer())
	if err := checkSetupForm(fn); err != nil {
		return machine, err
	}
	source, line := fn.FileLine(fn.Entry())
	source = filepath.Clean(source)
	if !filepath.IsAbs(source) {
		// With -trimpath the runtime reports import/path/file.go.
		meta, err := gosource.Resolve(startDir, trimmedPackage(source))
		if err != nil {
			return machine, fmt.Errorf("model: locating %s: %w", source, err)
		}
		source = filepath.Join(meta.Dir, filepath.Base(source))
	}
	name := functionName(fn.Name())
	if len(cfg.Overlay) > 0 {
		// Overrides can affect imported packages and linked blocks.
		cfg.Interpret = true
	}
	pkg, overlayDir, err := scenarioPackage(source, cfg.Overlay)
	if err != nil {
		return machine, err
	}
	var root *ssa.Function
	arity := reflect.TypeOf(scenario).NumIn()
	if compiled != nil {
		root = scenarioAt(pkg, source, compiled.offset)
	} else if strings.Contains(name, ".") {
		root = inline(pkg, source, line, arity)
		for file := range cfg.Overlay {
			if root == nil || overlayPath(overlayDir, file) != source {
				continue
			}
			original, _, err := scenarioPackage(source, nil)
			if err != nil {
				return machine, err
			}
			if !sameLiteral(root, inline(original, source, line, arity)) {
				root = nil
			}
		}
	} else if fn := pkg.Func(name); fn != nil {
		// A source overlay can move or replace a declaration.
		if pos := pkg.Prog.Fset.Position(fn.Pos()); pos.Filename == source && pos.Line == line {
			root = fn
		}
	}
	// A named declaration can stay on the same line while losing or
	// duplicating the case input. The history and input layouts are checked
	// separately when the machine is initialized.
	if root == nil || len(root.Params) != arity || !scenarioPointer(root.Params[0].Type()) ||
		root.Signature.Variadic() || root.Signature.Results().Len() != 0 || root.Signature.TypeParams().Len() != 0 {
		return machine, fmt.Errorf("model: cannot locate scenario at %s:%d (check that the test binary matches the source)", source, line)
	}
	if err := checkSetupBindings(root); err != nil {
		return machine, err
	}
	a, err := analyze(root, cfg)
	if err != nil {
		return machine, err
	}
	for _, t := range history {
		historyWidth(t)
	}
	if compiled != nil {
		a.compiledBlocks = compiled.code
	}
	a.historyTypes = history
	a.input = reflect.ValueOf(input)
	a.overlay = overlayLines(overlayDir, cfg.Overlay)
	machine = build(root, cfg.Mode, a, terminal)
	if check != nil {
		err = check(cfg, scenario, input, len(history) != 0, func(shared bool) Machine[ModelState] {
			// Reuse the loaded package, including any overlaid source.
			options := a
			if shared {
				options.sharedMemory, options.guarded, options.interpret = true, true, true
			}
			return build(root, cfg.Mode, options, terminal)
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

// A test binary's sources do not change while it runs. The directory
// listing and each package load, including errors, live for the process.
// sources maps each validated source path to its package loader.
var directories, packages, sources sync.Map

func scenarioPackage(source string, overlay map[string][]byte) (*ssa.Package, string, error) {
	if len(overlay) == 0 {
		if load, ok := sources.Load(source); ok {
			pkg, err := load.(func() (*ssa.Package, error))()
			return pkg, "", err
		}
	}
	dir := filepath.Dir(source)
	list, ok := directories.Load(dir)
	if !ok {
		list, _ = directories.LoadOrStore(dir, sync.OnceValues(func() (gosource.Package, error) { return gosource.List(dir) }))
	}
	meta, err := list.(func() (gosource.Package, error))()
	if err != nil {
		return nil, "", err
	}
	paths, err := meta.BinaryFiles(filepath.Base(source))
	if err != nil {
		return nil, "", fmt.Errorf("model: %w", err)
	}
	if len(overlay) > 0 {
		pkg, err := loadOverlay(meta, paths, overlay)
		return pkg, meta.Dir, err
	}
	key := strings.Join(paths, "\x00")
	load, ok := packages.Load(key)
	if !ok {
		load, _ = packages.LoadOrStore(key, sync.OnceValues(func() (*ssa.Package, error) {
			pkg, err := loadPackage(meta, paths)
			if err == nil {
				cache := newScopes(pkg.Prog)
				if compiledSetup != nil {
					cache.offsets = scenarioOffsets(pkg)
				}
				programScopes.Store(pkg.Prog, cache)
			}
			return pkg, err
		}))
	}
	sources.Store(source, load)
	pkg, err := load.(func() (*ssa.Package, error))()
	return pkg, "", err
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

// A shifted overlay can put another literal at the expected line.
// Require the same position in the enclosing functions as in the
// source that built the test binary.
func sameLiteral(a, b *ssa.Function) bool {
	for a != nil && b != nil {
		x, y := a.Prog.Fset.Position(a.Pos()), b.Prog.Fset.Position(b.Pos())
		if x.Filename != y.Filename || x.Line != y.Line {
			return false
		}
		p, q := a.Parent(), b.Parent()
		if p == nil || q == nil {
			if p != q {
				return false
			}
			// A different declaration can move onto the same lines.
			// Resolve its owner in the original package's type universe.
			if a.Signature.Recv() == nil {
				return b.Pkg.Func(a.Name()) == b
			}
			method := matchingMethod(a, b.Pkg)
			return method != nil && method == b.Object()
		}
		if slices.Index(p.AnonFuncs, a) != slices.Index(q.AnonFuncs, b) {
			return false
		}
		a, b = p, q
	}
	return false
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

type literalSite struct {
	source      string
	line, arity int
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
		index[offsetOf(fn)] = fn
	})
	return index
}

// Only the unedited package lives in the process cache. A fresh overlay
// has its own SSA identities and can move a setup within the file.
func scenarioAt(pkg *ssa.Package, source string, offset int) *ssa.Function {
	key := scenarioOffset{source, offset}
	if shared, ok := programScopes.Load(pkg.Prog); ok {
		if index := shared.(*scopes).offsets; index != nil {
			return index[key]
		}
	}
	var root *ssa.Function
	visitScenarios(pkg, func(fn *ssa.Function) {
		if offsetOf(fn) == key {
			root = fn
		}
	})
	return root
}

// inline finds a scenario literal by file, line and arity. A nil entry
// records an ambiguous site, which matters only if the caller asks for it.
func inline(pkg *ssa.Package, source string, line, arity int) *ssa.Function {
	var cache *scopes
	if shared, ok := programScopes.Load(pkg.Prog); ok {
		cache = shared.(*scopes)
	} else {
		cache = new(scopes)
	}
	cache.literals.Do(func() {
		index := map[literalSite]*ssa.Function{}
		visitScenarios(pkg, func(fn *ssa.Function) {
			if fn.Parent() == nil {
				return
			}
			pos := pkg.Prog.Fset.Position(fn.Pos())
			key := literalSite{pos.Filename, pos.Line, len(fn.Params)}
			if _, ok := index[key]; ok {
				fn = nil
			}
			index[key] = fn
		})
		cache.inline = index
	})
	root, ok := cache.inline[literalSite{source, line, arity}]
	if ok && root == nil {
		panic("put each scenario on its own line")
	}
	return root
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
	early               token.Pos // set for an early copy of an operand, see operandOrder
	inputs              []registerInput
	op                  *intrinsic // what a call runs, or nil
	entry               uint8      // resume offset in the generated block
	gap                 gapRule    // of op, or what directiveParks says for the start of a directive
	basic               uint8      // result kind of a bound narrow integer operation
	locks               bool       // the directive that starts here may take a lock, see waitLock
	deferred            int64      // of a defer statement with an op, its place in program.deferred plus one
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
	copies   map[ssa.Instruction]ssa.Instruction // see operandOrder
	opened   map[ssa.Instruction]token.Pos
	unshared bool // loads and stores do not park, see libraryStep
}

// A function owns the machine's saved register bases and any native
// or interpreted instructions. Managed frames may share a template.
type function struct {
	functionLayout
	frameTemplate
	native []registerBlock
	region registerRegion // runs every register instruction of the function
	keep   []*registerLayout
	fast   []instruction
	calls  []directCall
	arrays []arrayShape
	id     int64
}

// deferredOperation is an operation that a defer statement calls, with the
// types of its operands, which the collector needs to find references.
type deferredOperation struct {
	op       *intrinsic
	operands []types.Type
}

// deferOperation returns the place of a deferred operation in program.deferred
// plus one. Calls with the same types share it, so that where the program
// deferred a call does not tell two states apart.
func (p *program) deferOperation(op *intrinsic, c *ssa.CallCommon) int64 {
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

// function compiles fn once per program and reuses its register layout on
// later calls.
func (p *program) function(fn *ssa.Function) *function {
	return p.compiledFunction(p.resolveFunction(fn))
}

func (p *program) resolveFunction(fn *ssa.Function) *ssa.Function {
	if impl := p.replacements[fn]; impl != nil {
		return impl
	}
	return fn
}

// compiledFunction takes a target that already accounts for Replace.
// A replacement may itself be replaced at a different call site.
func (p *program) compiledFunction(fn *ssa.Function) *function {
	if f := p.funcs[fn]; f != nil {
		return f
	}
	if len(fn.Blocks) == 0 {
		panic(limitation("unsupported external call " + fn.String()))
	}
	// Publish f only once it is complete. A panic below leaves no
	// half-built function for a later call to find.
	f := &function{id: int64(len(p.list)), functionLayout: p.layout(fn)}
	if !p.reference {
		f.keep = make([]*registerLayout, len(f.code))
	}
	p.bindFunction(f)
	p.funcs[fn] = f
	p.list = append(p.list, f)
	return f
}

func (p *program) bindFunction(f *function) {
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
		switch i := ins.(type) {
		case ssa.CallInstruction:
			c := i.Common()
			if fn := c.StaticCallee(); p.reject[fn] != "" {
				op.op = rejected
			} else if p.yields[fn] {
				op.op = intrinsics["runtime.Gosched"]
			} else if p.replacements[fn] == nil {
				op.op = operationOf(c)
				if op.op != nil && len(c.Args) > len(words{}) {
					panic(limitation("internal error: too many operands for " + op.op.name))
				}
			}
			if op.op != nil {
				op.gap = op.op.gap
			}
			if _, ok := i.(*ssa.Defer); ok && op.op != nil {
				templates = nil // index in this program's deferred operations
				op.deferred = p.deferOperation(op.op, c)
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
			op.size = width(i.Type().Underlying().(*types.Pointer).Elem())
			if !i.Heap {
				// A local Alloc names one variable per call, so each
				// gets a fixed slot after the frame's base.
				op.offset = frameWords
				frameWords += op.size
			}
		case *ssa.UnOp:
			if i.Op == token.MUL {
				op.size = width(i.Type())
				if pc > 0 {
					op.rangeResume = resumesRange(f.code[pc-1], i)
				}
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
	if !p.reference {
		if p.compiledBlocks == nil {
			p.lower(f)
		}
		p.cacheInputs(f)
		if p.compiledBlocks == nil && !p.interpret && haveBlocks.Load() {
			p.bindBlocks(f)
		}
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
func (p *program) layout(fn *ssa.Function) functionLayout {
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
	appends, order := orderMapAppends(fn), orderOperands(fn)
	emit := func(ins ssa.Instruction) {
		f.code = appends.emit(f.code, ins)
		if v, ok := ins.(ssa.Value); ok {
			f.slots[v] = len(f.slots)
		}
	}
	if order != nil {
		f.copies, f.opened = order.copies, order.opened
	}
	skip := func(ins ssa.Instruction) bool {
		if init != nil && (init.importInit(fn, ins) || init.preinitialized[ins]) {
			return true
		}
		// Evaluate blank initializers for their side effects, but keep
		// the words zero in comparisons, boxes and map keys.
		store, ok := ins.(*ssa.Store)
		return ok && blankField(store.Addr)
	}
	for _, block := range fn.Blocks {
		f.start[block] = len(f.code)
		order.emitBlock(block, skip, emit)
	}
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

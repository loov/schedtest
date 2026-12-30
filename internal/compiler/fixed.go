// Package compiler emits Go for fixed layouts and resumable blocks from SSA.
// The package builder adds the generated code to a temporary test overlay.
package compiler

import (
	"fmt"
	"go/constant"
	"go/token"
	"go/types"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/tools/go/ssa"
)

type emitter struct {
	sameError       func(*ssa.Global, *ssa.Global) (bool, bool)
	controls        map[*ssa.Call]CallControl
	loweredControls map[*ssa.Call]bool
	metered         bool
	sharedMemory    bool
	replacements    map[*ssa.Function]*ssa.Function
	code            Source
	root            *ssa.Function
	frame           *ssa.Function
	observeCall     func(*ssa.Function, bool)
	operands        OperandOrder
	source          func(token.Position) string
	panicType       func(types.Type) string
	parameter       string
	checkZeroCase   bool
	groupSize       *caseValue
	initVars        []types.Type
	initCode        []string
	timeAdd         bool
	assertions      bool
	concat          bool
	printf          bool
	errno           bool
	formatTypes     []*types.Named
	panics          bool
	mutexes         map[int]bool
	initialLocks    map[int]*initialLock
	locks           LockObservations
	waitBudget      map[int]int
	conditions      map[int]*condition
	tables          map[int]*table
	privateTables   []*table
	channels        map[int]*channel
	ops             []*communication
	allowStruct     func(*types.Named) bool
	intrinsic       func(*ssa.Function) bool
	records         records
	setupFields     int
	fields          map[ssa.Value]int
	types           []types.Type
	headers         []*viewCell
	arrayShift      map[int]int
	memoryBases     []int64 // first replay word of each setup array
	published       map[ssa.Value]*backing
	publishedJoins  map[ssa.Value]bool
	sites           []*backing
	sizing          bool
	edges           bool
	nodes           []*types.Named
	initialEdges    []initialEdge
	initialValues   []initialValue
	initialIndex    map[scalarCell]int
	lanes           *laneGroup
	groups, checks  []*body
	eventually      *body
	responses       []response
	predicates      []namedPredicate
	clock           bool
	timerSlots      int
	timerControls   bool
	tickers         bool
	bits            bool
	leaves          []*ssa.Function
	labels          []string
	dynamicLabels   bool
	checkRead       uint64
}

// Visit actors before checks. Read the current groups on each pass
// because lane planning can merge registrations during setup.
func (e *emitter) bodies(yield func(*body) bool) {
	for _, list := range [][]*body{e.groups, e.checks} {
		for _, b := range list {
			if !yield(b) {
				return
			}
		}
	}
}

type body struct {
	metered      bool
	predicate    bool
	calls        []*continuation
	callerSlots  map[ssa.Value]bool
	stack        *frameStack
	summarized   bool
	shared       map[*ssa.BasicBlock]*ssa.BasicBlock
	blocks       []*ssa.BasicBlock
	elided       map[*ssa.BasicBlock]int
	entry        map[*ssa.BasicBlock]*ssa.BasicBlock
	merges       map[*ssa.BasicBlock][]*returnSlot
	results      map[ssa.Value]ssa.Value
	actors       map[ssa.Value]bool
	scope        map[ssa.Instruction]*ssa.Call
	unwind       map[*ssa.Defer]*resultDefer
	loops        []backEdge
	leaves       map[*ssa.Call]leafCall
	code         []ssa.Instruction
	live         map[ssa.Instruction]map[ssa.Value]bool
	tables       map[ssa.Instruction]*table
	mapChecks    []*ssa.Lookup
	clockOps     map[*ssa.Call]clockOp
	timer        map[ssa.Instruction]*channelTimer
	timerChanges map[ssa.Instruction]*timerChange
	staticCells  map[ssa.Value]*ssa.Alloc
	channels     map[ssa.Value]*channel
	comm         map[ssa.Instruction]*communication
	builtins     map[ssa.Instruction]*channel
	closeGate    ssa.Instruction
	selectGaps   map[ssa.Instruction]bool
	memory       map[ssa.Instruction]memoryAccess
	argWrites    map[ssa.Instruction]bool
	atomic       map[ssa.Instruction]*atomicOp
	mutex        map[ssa.Instruction]*mutexOp
	unlockGaps   bool
	foreignRead  bool
	elementArgs  bool
	readerIDs    []int
	wait         map[ssa.Instruction]*waitOp
	cond         map[ssa.Instruction]*condOp
	lockerReads  map[ssa.Value]*condition
	laneMutex    map[ssa.Instruction]bool
	laneCalls    map[*ssa.Call]*laneBindings
	comparisons  map[ssa.Instruction]*laneComparison
	assertions   map[ssa.Instruction]*assertion
	formats      map[ssa.Value]*formatOp
	panics       map[ssa.Instruction]ssa.Value
	guards       map[ssa.Instruction]bool
	faults       map[ssa.Instruction]ssa.Instruction
	index        map[ssa.Value]bool
	named        map[ssa.Value][]string
	omit         map[ssa.Instruction]bool
	impossible   map[*ssa.BasicBlock]bool
	fn           *ssa.Function
	records      records
	own          map[ssa.Value]int
	observer     laneObserver
	captures     map[ssa.Value]int
	bound        map[ssa.Value]ssa.Value // load of a setup function or bound method
	views        map[ssa.Value]*viewCell
	site         string
	entryPos     token.Pos
	first, end   int // global actor IDs in [first,end), or both zero for a check
	suffix       string
	stores       []*ssa.Store
	layout       *layout
	gates        []gate
	varCount     bool
	vals, saved  []ssa.Value
	names        map[ssa.Value]string
}

func newBody() *body {
	return &body{omit: map[ssa.Instruction]bool{}, records: records{}, captures: map[ssa.Value]int{}, views: map[ssa.Value]*viewCell{}}
}

func (e *emitter) line(s string, args ...any) { e.code.Line(s, args...) }

func site(fn *ssa.Function, p token.Pos) string {
	if !p.IsValid() {
		p = fn.Pos()
	}
	pos := fn.Prog.Fset.Position(p)
	return fmt.Sprintf("%s:%d", filepath.Base(pos.Filename), pos.Line)
}

// Keep the logical location for diagnostics but look up the line in
// the actual input file, even when a //line directive names another.
func (e *emitter) replaySite(fn *ssa.Function, p token.Pos) string {
	where := " ./" + site(fn, p)
	if p.IsValid() {
		if line := e.source(fn.Prog.Fset.PositionFor(p, false)); line != "" {
			where += "  " + line
		}
	}
	return where
}

// Diagnostic retains the logical source position, including //line
// directives, when an error crosses the specialization boundary.
type Diagnostic struct {
	Pos token.Position
	Err error
}

func (d *Diagnostic) Error() string { return d.Err.Error() }
func (d *Diagnostic) Unwrap() error { return d.Err }

func fail(fn *ssa.Function, ins ssa.Instruction, reason string) {
	p := fn.Pos()
	if ins != nil && ins.Pos().IsValid() {
		p = ins.Pos()
	}
	panic(&Diagnostic{Pos: fn.Prog.Fset.Position(p), Err: fmt.Errorf("%s: %s: %s", site(fn, p), fn, reason)})
}

// LockObservations records which lock state the model can observe.
// Analysis visits all reachable code, including registrations that
// specialization skips for the particular setup.
type LockObservations struct {
	TryLocks  bool
	TryWriter bool
	Holders   bool
	SyncState bool
}

// FixedConfig supplies the model decisions for one specialization.
type FixedConfig struct {
	Invariant    *ssa.Function                           // optional check on a pointer case
	Frame        *ssa.Function                           // force an explicit frame for comparison with inlining
	ObserveCall  func(target *ssa.Function, framed bool) // optional report of each expanded call
	SharedMemory bool
	Globals      []Global
	Locks        LockObservations
	Operands     OperandOrder
	Source       func(token.Position) string                 // text at a replay site
	PanicType    func(types.Type) string                     // identity of a panic payload
	SameError    func(*ssa.Global, *ssa.Global) (bool, bool) // identity and whether it is proven
	Controls     []CallControl
	Intrinsic    func(*ssa.Function) bool        // the Go body omits modeled behavior
	AllowStruct  func(*types.Named) bool         // no implicit contract checks
	Replacements map[*ssa.Function]*ssa.Function // original declaration to implementation
}

// Fixed accepts bounded actor groups with scalar values,
// bounded arrays and slices, and individually allocated nodes. The
// caller has checked the scenario signature and model reachability.
func Fixed(root *ssa.Function, cfg FixedConfig) (src Source, err error) {
	defer func() {
		if r := recover(); r != nil {
			if msg, ok := r.(*Diagnostic); ok {
				err = fmt.Errorf("%s: %w", root, msg)
				return
			}
			panic(r)
		}
	}()
	e := &emitter{
		root: root, frame: cfg.Frame, observeCall: cfg.ObserveCall, sharedMemory: cfg.SharedMemory, locks: cfg.Locks,
		operands: cfg.Operands, source: cfg.Source, panicType: cfg.PanicType,
		intrinsic: cfg.Intrinsic, allowStruct: cfg.AllowStruct,
		replacements: cfg.Replacements, sameError: cfg.SameError,
		records: records{}, fields: make(map[ssa.Value]int),
	}
	if len(cfg.Controls) > 0 {
		e.controls = make(map[*ssa.Call]CallControl)
		e.loweredControls = make(map[*ssa.Call]bool)
		for _, op := range cfg.Controls {
			e.controls[op.Call] = op
		}
	}
	e.setup(cfg.Invariant, cfg.Globals)
	if len(e.initialLocks) > 0 && e.lanes != nil {
		fail(root, e.lanes.at, "locks acquired in setup need fixed actor and lock identities")
	}
	e.setupFields = len(e.types)
	for b := range e.bodies {
		e.flow(b)
	}
	for _, op := range cfg.Controls {
		if !e.loweredControls[op.Call] {
			fail(op.Call.Parent(), op.Call, "configured call outside an expanded actor")
		}
	}
	// Bounds proofs must include writes from every actor before we
	// decide which indexing operations can enter the unwind stack.
	e.collectViews()
	for b := range e.bodies {
		e.exits(b)
	}
	// A release in a later group can add pauses to earlier groups.
	// Decide which releases suspend before computing live registers.
	if e.sharedMemory {
		e.planMemory()
	}
	e.planReaders()
	for _, b := range e.groups {
		b.planCloses(e.locks.TryLocks)
		e.planUnlocks(b)
		if len(b.timerChanges) > 0 || len(b.cond) > 0 {
			b.planNotifications(e.locks.TryLocks)
		}
		b.liveness()
	}
	for _, b := range e.checks {
		b.planCloses(e.locks.TryLocks)
		b.liveness()
	}
	e.planViews()
	for b := range e.bodies {
		e.planBody(b)
	}
	e.planStrides()
	if e.frame != nil && !slices.ContainsFunc(e.groups, func(b *body) bool { return len(b.calls) > 0 }) {
		fail(e.frame, nil, "no direct invocation for explicit frame")
	}
	e.line("package %s", root.Pkg.Pkg.Name())
	// The prefix also keeps imports distinct from source type names.
	e.line(`import @st "github.com/loov/schedtest"`)
	changeLabels := e.changeLabels()
	if e.checkZeroCase {
		e.line(`import @reflect "reflect"`)
	}
	if e.checkZeroCase || len(e.groups) == 0 || e.printf || e.groupSize != nil || e.clock || len(changeLabels) > 0 {
		e.line(`import @fmt "fmt"`)
	}
	if e.clock {
		e.line(`import @time "time"`)
	}
	if e.bits {
		e.line(`import @bits "math/bits"`)
	}
	if e.errno {
		e.line(`import @syscall "syscall"`)
	}
	for i, t := range e.formatTypes {
		e.line("type @formatType%dSSA = %s", i, t.Obj().Name())
	}
	for id := range e.types {
		if m := e.tables[id]; m != nil {
			m.code(e)
		}
	}
	for _, m := range e.privateTables {
		m.code(e)
	}
	e.tableKeys()
	e.nodeTypes()
	e.channelCode()
	e.readerCode()
	e.line("type @worldSSA struct {")
	if e.clock {
		e.line("Clock struct{Now int64; Wake [%d]int64", len(e.labels))
		if e.timerControls {
			e.line("Stopping int")
		}
		if e.timerSlots > 0 {
			e.line("Timers [%d]int64", e.timerSlots)
			if e.tickers {
				e.line("Periods [%d]int64", e.timerSlots)
			}
		}
		e.line("}")
	}
	for i, t := range e.types {
		if e.tables[i] != nil {
			e.line("W%d @table%dSSA", i, i)
			continue
		}
		if scalar := atomicScalar(t); scalar != nil {
			e.line("W%d %s", i, scalar)
			continue
		}
		if e.conditions[i] != nil {
			e.line("W%d [%d]bool", i, len(e.labels))
			continue
		}
		if isTime(t) {
			e.line("W%d @st.ModelTime", i)
			continue
		}
		if isOnce(t) {
			e.line("W%d uint8", i)
			continue
		}
		if isWaitGroup(t) {
			e.line("W%d int32", i)
			continue
		}
		if isRWMutex(t) {
			if e.tracksReaders(i) {
				e.line("W%d @readersSSA", i)
			} else if e.locks.TryWriter {
				e.line("W%d struct{readers,writer,pending int}", i)
			} else {
				e.line("W%d struct{readers,writer int}", i)
			}
			continue
		}
		if e.mutexes[i] {
			e.line("W%d bool", i)
			continue
		}
		switch t := t.(type) {
		case *types.Chan:
			ch := e.channels[i]
			e.line("W%d struct{Data [%d]uint64;N uint32;Closed bool", i, ch.words())
			if ch.size != nil {
				e.line("Cap uint8")
			}
			e.line("}")
		case *types.Array:
			e.line("W%d [%d]%s", i, e.arrayLen(i, t), e.storedType(t.Elem()))
		case *types.Pointer:
			e.line("W%d @addrSSA", i)
		case *types.Slice:
			e.line("W%d @sliceSSA", i)
		default:
			e.line("W%d %s", i, t)
		}
	}
	if e.hasChannels() {
		e.line("Wait [%d]@pendingSSA", len(e.labels))
	}
	if e.timeAdd {
		e.line("TimeLimit bool")
	}
	if e.concat {
		e.line("TextLimit bool")
	}
	if e.metered {
		e.line("InstructionLimit @st.Limitation")
	}
	if e.assertions {
		e.line("Failure @st.Violation")
	}
	if e.panics {
		e.line("Panic @st.ModelPanic")
	}
	e.frames()
	lanes := e.symmetryGroups()
	if lanes != nil {
		e.laneCode(lanes)
	}
	e.line("func @valueSSA[T any](x T) T{return x}")
	for i, fn := range e.leaves {
		e.emitLeaf(i, fn)
	}
	for b := range e.bodies {
		e.lower(b)
	}
	e.dispatch(e.collect())
	e.machine(changeLabels, lanes)
	return e.code, nil
}

// method identifies a call by its resolved declaration on the receiver's
// own method set. A promoted method or an indirect call cannot qualify.
func method(call ssa.CallInstruction, param ssa.Value, name string) bool {
	c := call.Common()
	if len(c.Args) == 0 || c.Args[0] != param {
		return false
	}
	fn := c.StaticCallee()
	obj, idx, _ := types.LookupFieldOrMethod(param.Type(), false, nil, name)
	return fn != nil && obj != nil && len(idx) == 1 && fn.Object() == obj
}

func registerValue(t types.Type) bool { return registerScalar(t) || isTime(t) }

// Keep the declared integer type for SSA dispatch. Registers and
// arithmetic use its underlying width, including after a suspension.
// Containers, formatting and interfaces have their own type checks.
func registerScalar(t types.Type) bool {
	if scalar(t) {
		return true
	}
	b, ok := t.Underlying().(*types.Basic)
	return ok && b.Info()&types.IsInteger != 0
}

func scalar(t types.Type) bool {
	b, ok := t.(*types.Basic)
	return ok && b.Info()&(types.IsBoolean|types.IsInteger|types.IsString) != 0
}

func (s *setup) emit(ins ssa.Instruction) {
	e, fn := s.emitter, s.root
	switch x := ins.(type) {
	case *ssa.MakeMap:
		s.makeTable(x)
	case *ssa.MapUpdate:
		s.populateTable(x)
	case *ssa.MakeClosure:
	case *ssa.MakeChan:
		s.makeChannel(x)
	case *ssa.FieldAddr:
		if id, ok := e.fields[x.X]; ok && e.conditions[id] != nil && condLocker(x) {
			e.fields[x] = id
			return
		}
		if !e.records.bind(x, e.fields) {
			fail(fn, x, "unknown setup field owner")
		}
	case *ssa.Alloc:
		t := x.Type().(*types.Pointer).Elem()
		if s.caseScalar(t) {
			e.fields[x] = len(e.types)
			e.types = append(e.types, t.Underlying())
			return
		}
		if _, ok := t.Underlying().(*types.Map); ok {
			return
		}
		if namedIndex(t) {
			s.named = append(s.named, x)
			e.fields[x] = len(e.types)
			e.types = append(e.types, t)
			return
		}
		if ptr, ok := types.Unalias(t).(*types.Pointer); ok && syncType(ptr.Elem(), "Cond") {
			id := len(e.types)
			e.fields[x] = id
			e.types = append(e.types, t)
			e.conditions[id] = &condition{field: id, mutex: -1, site: x}
			return
		}
		if isTime(t) || atomicScalar(t) != nil || isWaitGroup(t) || isOnce(t) {
			e.fields[x] = len(e.types)
			e.types = append(e.types, t)
			return
		}
		if isMutex(t) || isRWMutex(t) {
			e.fields[x] = len(e.types)
			e.mutexes[len(e.types)] = true
			e.types = append(e.types, t)
			return
		}
		if _, ok := t.Underlying().(*types.Struct); ok {
			e.records[x] = e.record(x, t)
			return
		}
		switch t := t.(type) {
		case *types.Chan:
			// Bind this variable to its channel at the sole setup store.
			s.channelCells = append(s.channelCells, x)
			return
		case *types.Pointer:
			if a, ok := t.Elem().(*types.Array); ok && scalar(a.Elem()) {
				return
			}
			// A zero-initialized node root uses the same packed
			// representation as an element of an array of roots.
			if e.node(t.Elem()) {
				e.edges = true
				e.fields[x] = len(e.types)
				e.types = append(e.types, t)
				return
			}
			if e.element(t.Elem()) {
				return
			}
		case *types.Slice:
			if _, record := t.Elem().Underlying().(*types.Struct); record || e.element(t.Elem()) {
				return
			}
		}
		if a, ok := types.Unalias(t).(*types.Array); ok && !scalar(a.Elem()) && scalarArray(a) {
			e.records[x] = e.record(x, a)
			return
		}
		a, ok := t.(*types.Array)
		if ok && s.laneArray(x, a) {
			return
		}
		if !scalar(t) && (!ok || a.Len() == 0 || !e.element(a.Elem())) {
			fail(fn, x, "unsupported shared type "+t.String())
		}
		e.fields[x] = len(e.types)
		e.types = append(e.types, t)
	case *ssa.Store:
		if _, ok := x.Val.Type().Underlying().(*types.Map); ok {
			s.bindTable(x)
		} else if id, ok := e.fields[x.Addr]; ok && e.conditions[id] != nil {
			s.initCond(x, e.conditions[id])
		} else if id, ok := e.fields[x.Addr]; ok && isTime(e.types[id]) {
			// Setup precedes every clock move, including a delay
			// chosen before another actor's first step.
			if call, ok := x.Val.(*ssa.Call); !ok || clockOperation(call) != nowOp {
				fail(fn, x, "need a setup time.Now value")
			}
			s.initCode = append(s.initCode, Fragment("m.Initial.W%d=@st.ModelNow(1)", id))
		} else if v, ok := x.Val.(*caseValue); ok {
			s.storeCase(x, x.Addr, v)
		} else if c, ok := x.Val.(*ssa.Const); ok && namedIndex(c.Type()) {
			id, ok := e.fields[x.Addr]
			if !ok || !types.Identical(e.types[id], c.Type()) {
				fail(fn, x, "unknown index destination")
			}
			e.initialize(setupView{field: id}, c)
		} else if vals := s.copies[x.Val]; vals != nil {
			r := e.records[x.Addr]
			if r == nil || r.end-r.slot != len(vals) {
				fail(fn, x, "unknown setup struct destination")
			}
			for i, c := range vals {
				e.initialize(setupView{field: r.slot + i}, c)
			}
		} else if _, ok := x.Val.Type().(*types.Chan); ok {
			s.initChannel(x)
		} else {
			e.viewInstruction(&s.views, ins)
		}
	case *ssa.UnOp:
		if r := e.records[x.X]; r != nil && x.Op == token.MUL {
			s.copies[x] = e.loadRecord(x, r)
		} else {
			e.viewInstruction(&s.views, ins)
		}
	case *ssa.IndexAddr:
		if e.records.bindRow(x, e.fields) {
			return
		}
		e.viewInstruction(&s.views, ins)
		r := s.views.values[x]
		if a := s.arrays[r.field]; a != nil {
			e.records[x] = a.rows[r.low]
			delete(s.views.values, x)
		}
	case *ssa.Slice:
		e.viewInstruction(&s.views, ins)
	case *ssa.Call:
		if s.acquireInitial(x) {
			return
		}
		if s.declareLanes(x) {
			return
		}
		args := x.Call.Args
		if len(args) < 2 {
			fail(fn, x, "unknown setup call")
		}
		b := s.registration(x, args[len(args)-1])
		switch {
		case method(x, fn.Params[0], "Group"), method(x, fn.Params[0], "Go"):
			if e.groupSize != nil {
				fail(fn, x, "case-sized group must be the final actor registration")
			}
			b.first = len(e.labels)
			if len(e.groups) != 0 {
				b.suffix = strconv.Itoa(len(e.groups))
			}
			var label string
			switch name := args[1].(type) {
			case *ssa.Const:
				label = constant.StringVal(name.Value)
			case *caseValue:
				e.dynamicLabels = true
			default:
				fail(fn, x, "need constant or case actor name")
			}
			if len(args) == 4 {
				var n int
				if size, dynamic := args[2].(*caseValue); dynamic {
					// Keep the actor slots comparable and reserve up to the
					// same total as the reduction masks can represent.
					n = 64 - b.first
					if n < 1 {
						fail(fn, x, "no room for case-sized group")
					}
					e.groupSize = size
				} else {
					n = count(fn, x, args[2])
				}
				for i := range n {
					e.labels = append(e.labels, fmt.Sprintf("%s[%d]", label, i))
				}
			} else {
				if label == "" {
					label = fmt.Sprintf("actor%d", b.first)
				}
				e.labels = append(e.labels, label)
			}
			b.end = len(e.labels)
			if name, ok := args[1].(*caseValue); ok {
				// Freeze each name at registration, before later setup
				// writes to the input. Only Go defaults an empty name.
				if len(args) == 4 {
					// The static suffix is already "[index]". Bound the
					// loop even when group size validation will fail.
					s.initCode = append(s.initCode, Fragment(`for i:=range min(%s,%d){j:=%d+i; @labelsSSA[j]=%s+@labelsSSA[j]}`, s.expr(x, args[2]), b.end-b.first, b.first, name.expr))
				} else {
					s.initCode = append(s.initCode, Fragment(`if name:=%s; name!=""{@labelsSSA[%d]=name}`, name.expr, b.first))
				}
			}
			s.register(x.Pos(), b)
		case method(x, fn.Params[0], "Invariant"):
			e.addCheck(b, false)
		case method(x, fn.Params[0], "Predicate"), method(x, fn.Params[0], "Cover"):
			name, ok := args[1].(*ssa.Const)
			if !ok || constant.StringVal(name.Value) == "" {
				fail(fn, x, "need a nonempty constant predicate name")
			}
			label := constant.StringVal(name.Value)
			for _, p := range e.predicates {
				if p.name == label {
					fail(fn, x, "duplicate predicate "+label)
				}
			}
			e.predicates = append(e.predicates, namedPredicate{label, e.addCheck(b, true), method(x, fn.Params[0], "Cover")})
		case method(x, fn.Params[0], "Eventually"):
			if e.eventually != nil {
				fail(fn, x, "multiple eventual conditions")
			}
			e.eventually = e.addCheck(b, true)
		case method(x, fn.Params[0], "LeadsTo"):
			name, ok := args[1].(*ssa.Const)
			if !ok {
				fail(fn, x, "dynamic response name")
			}
			when := s.registration(x, args[2])
			e.responses = append(e.responses, response{constant.StringVal(name.Value), e.addCheck(when, true), e.addCheck(b, true)})
		default:
			fail(fn, x, "unknown setup call")
		}
	default:
		fail(fn, x, fmt.Sprintf("unsupported setup operation %T", ins))
	}
}

func count(fn *ssa.Function, x *ssa.Call, v ssa.Value) int {
	if c, ok := v.(*ssa.Const); ok {
		if n, ok := integerValue(c); ok && n > 0 && n <= 1024 {
			return int(n)
		}
	}
	fail(fn, x, "expected constant count in 1..1024")
	return 0
}

type gate struct {
	caller      *continuation
	block       *ssa.BasicBlock
	pc          int
	at          ssa.Instruction
	comm        *communication
	label       string
	variants    int
	choices     ssa.Value
	options     []string
	table       ssa.Value
	live        []ssa.Value
	slots       []ssa.Value // nil entries use the explicit caller frame
	arrays      []int
	bypass      map[int]bool
	read, write uint64
}

func (e *emitter) planBody(b *body) {
	b.checkLoops()
	e.metered = e.metered || b.metered
	fn := b.fn
	l := e.layout(b)
	b.shareCalls(l)
	if b.summarized && b.stack == nil {
		fail(b.fn, nil, "summarized recursion requires shared caller frames")
	}
	gates := []gate{{variants: 1}}
	var vals []ssa.Value
	names := map[ssa.Value]string{}
	for _, block := range b.blocks {
		if b.impossible[block] || b.shared[block] != nil {
			continue
		}
		for _, slot := range b.merges[block] {
			names[slot] = fmt.Sprintf("r%d", len(vals))
			vals = append(vals, slot)
		}
		for _, ins := range block.Instrs {
			if b.omit[ins] || b.assertions[ins] != nil {
				continue
			}
			if x, ok := ins.(*ssa.BinOp); ok && b.end != 0 && concatenates(x) {
				e.concat = true
			}
			if _, pause := b.live[ins]; pause {
				g := gate{caller: b.caller(block), block: block, pc: len(gates), at: ins, comm: b.comm[ins]}
				if _, memory := b.memory[ins]; memory {
					g.label, g.variants = "read", 1
					if _, write := ins.(*ssa.Store); write {
						g.label = "write"
					}
				} else if op := b.timerChanges[ins]; op != nil {
					kind := "Timer"
					if b.timer[ins].ticker {
						kind = "Ticker"
					}
					g.label, g.variants = kind+".Stop", 1
					if op.reset != nil {
						g.label = kind + ".Reset"
					}
				} else if b.timer[ins] != nil {
					g.label, g.variants = "channel", 1
				} else if ctrl, ok := ins.(*callControl); ok {
					g.label, g.variants = "yield", 1
					if ctrl.sleep != nil {
						g.label = "wake"
					}
				} else if _, ok := ins.(*onceEnter); ok {
					g.label, g.variants = "Once.Do", 1
				} else if op := b.atomic[ins]; op != nil {
					g.label, g.variants = op.label, 1
				} else if op := b.cond[ins]; op != nil {
					g.label, g.variants = "reacquire", 1
					if op.kind == condEntry || op.kind == condPark {
						g.label = "Cond.Wait"
					} else if op.kind == condWait && op.mode != plainLock {
						g.label = op.lock().label()
					} else if op.kind == condSignal {
						g.label = "signal"
					} else if op.kind == condBroadcast {
						g.label = "Cond.Broadcast"
					}
				} else if b.wait[ins] != nil {
					g.label, g.variants = "WaitGroup.Wait", 1
				} else if op := b.mutex[ins]; op != nil {
					g.label, g.variants = op.label(), 1
				} else if b.laneMutex[ins] {
					g.label, g.variants = "lock", 1
				} else if ins == b.closeGate {
					g.label, g.variants = "close", 1
				} else if g.comm == nil {
					x := ins.(*ssa.Call)
					named := b.actorMethod(x, "ChooseNamed")
					if !named && !b.actorMethod(x, "Step") && !b.actorMethod(x, "Choose") {
						fail(fn, x, "unsupported call")
					}
					label, ok := x.Call.Args[1].(*ssa.Const)
					if !ok {
						fail(fn, x, "dynamic label")
					}
					g.label, g.variants = constant.StringVal(label.Value), 1
					if named {
						e.planChoice(b, l, &g, x)
					} else if len(x.Call.Args) == 3 {
						n := x.Call.Args[2]
						if _, ok := n.(*ssa.Const); ok {
							g.variants = count(fn, x, n)
						} else {
							// A later write must not change an already parked offer.
							g.choices = n
							b.varCount = true
						}
					}
				}
				for _, v := range vals {
					if b.live[ins][v] {
						if bitPair(v) {
							fail(fn, ins, "math/bits pair live across step")
						}
						if tableTuple(v) {
							fail(fn, ins, "map tuple live across step")
						}
						if channelTuple(v) {
							fail(fn, ins, "channel tuple live across step")
						}
						if f, ok := v.(*ssa.FieldAddr); ok && l.recordRows[f.X] == nil {
							fail(fn, f, "field address live across a step")
						}
						if b.stack != nil && v == b.stack.countdown {
							continue
						}
						if b.shared != nil && g.caller != nil && g.caller.live[v] {
							if _, ref := l.refs[v]; !ref || b.stack != nil && len(b.stack.sites) > 1 {
								continue
							}
						}
						g.live = append(g.live, v)
					}
				}
				if g.caller == nil || b.stack == nil || len(b.stack.sites) == 1 {
					for _, prev := range b.code {
						if alloc, ok := prev.(*ssa.Alloc); ok && e.published[alloc] == nil && b.live[ins][alloc] {
							g.arrays = append(g.arrays, l.alloc[alloc].id)
						}
					}
				}
				gates = append(gates, g)
			}
			if v, ok := ins.(ssa.Value); ok {
				if tm := b.timer[ins]; tm != nil && (ins == tm.start || tm.ticker && b.timerChanges[ins] != nil) {
					continue
				}
				if _, load := v.(*ssa.UnOp); load && (b.tables[ins] != nil || b.memory[ins].static) {
					// The binding is static. Only the read gate survives.
					continue
				}
				if op := b.atomic[ins]; op != nil && op.kind == "Store" {
					continue
				}
				if op := b.mutex[ins]; op != nil && !op.try {
					continue
				}
				if b.cond[ins] != nil || b.wait[ins] != nil || signalReceive(v) || b.index[v] || b.channels[v] != nil || b.laneMutex[ins] {
					continue
				}
				if call, ok := v.(*ssa.Call); ok && builtin(call) != "" && b.timer[ins] == nil {
					if b.tables[call] != nil {
						if builtin(call) != "len" {
							continue
						}
					} else if b.builtins[call] != nil {
						if builtin(call) == "close" {
							continue
						}
					} else if len(l.refs) == 0 {
						fail(fn, call, "unsupported builtin")
					}
				}
				if _, alloc := v.(*ssa.Alloc); alloc && e.published[v] == nil {
					if _, ok := l.alloc[v]; !ok {
						fail(fn, ins, "unsupported allocation")
					}
					continue
				}
				if _, addr := v.(*ssa.IndexAddr); addr && len(l.refs) == 0 && l.recordRows[v] == nil {
					continue
				}
				_, copyArray := l.copies[ins]
				if load, ok := ins.(*ssa.UnOp); ok && load.Op == token.MUL && scalarRow(load.Type()) && l.sharedRow(e, b, load.X) {
					copyArray = true
				}
				if _, ref := l.refs[v]; !ref && l.recordRows[v] == nil && !registerValue(v.Type()) && !e.caseLoad(b, v) && !channelTuple(v) && !bitPair(v) && b.tables[ins] == nil && !copyArray {
					fail(fn, ins, "non-scalar register")
				}
				names[v] = fmt.Sprintf("r%d", len(vals))
				vals = append(vals, v)
			}
		}
	}
	b.layout, b.gates, b.vals, b.names = l, gates, vals, names
	b.assignSlots(e)
}

// The program counter determines which registers a frame contains.
// At each pause the nth live scalar of a given type uses its nth
// field. References keep their own fields for relocation. Keep the
// original field order for lanes, where it also orders the workers.
func (b *body) assignSlots(e *emitter) {
	b.planCallerSlots(e)
	pool := map[types.Type][]ssa.Value{}
	seen := map[ssa.Value]bool{}
	for _, g := range b.gates {
		for _, v := range g.live {
			if !seen[v] {
				pool[v.Type()] = append(pool[v.Type()], v)
				seen[v] = true
			}
		}
	}
	clear(seen)
	for i := range b.gates {
		g := &b.gates[i]
		count := map[types.Type]int{}
		for _, v := range g.live {
			if b.callerSlots[v] {
				g.slots = append(g.slots, nil)
				continue
			}
			slot := v
			if t := v.Type(); b.own == nil && scalar(t) {
				slot = pool[t][count[t]]
				count[t]++
			}
			g.slots = append(g.slots, slot)
			if !seen[slot] {
				b.saved = append(b.saved, slot)
				seen[slot] = true
			}
		}
	}
}

func (e *emitter) lower(b *body) {
	fn, actor := b.fn, b.end != 0
	l, gates, vals, names := b.layout, b.gates, b.vals, b.names
	if b.own != nil {
		e.line("func %s(s *@worldSSA,c @st.Choice,j *@st.Journal){ row:=&s.Actors%s[c.Actor-%d];f:=&row.frame", e.resumeName(b), b.suffix, b.first)
	} else if actor {
		e.line("func %s(s *@worldSSA,c @st.Choice,j *@st.Journal){ f:=&s.Actors%s[c.Actor-%d]", e.resumeName(b), b.suffix, b.first)
	} else if b.predicate {
		e.line("func @check%sSSA(s *@worldSSA)bool{", b.suffix)
	} else {
		e.line("func @check%sSSA(s *@worldSSA)error{", b.suffix)
	}
	for _, slot := range l.private {
		e.line("var %s [%d]%s; _=%s", slot.name(), slot.size, slot.elem, slot.name())
	}
	for _, v := range vals {
		if _, ok := l.refs[v]; ok {
			e.line("var a%s @addrSSA;_=a%s", names[v], names[v])
		}
		if l.recordRows[v] != nil {
			e.line("var %s int;_=%s", names[v], names[v])
		} else if a, ok := v.(*ssa.MakeMap); ok {
			e.line("var %s %s;_=%s", names[v], b.tables[a].name(), names[v])
		} else if it, ok := v.(*ssa.Range); ok {
			e.line("var %s %s;_=%s", names[v], b.tables[it].cursor(), names[v])
		} else if next, ok := v.(*ssa.Next); ok {
			t := b.tables[next].typ
			e.line("var %s struct{ok bool;key %s;value %s};_=%s", names[v], t.Key(), t.Elem(), names[v])
		} else if bitPair(v) {
			e.line("var %s [2]%s;_=%s", names[v], v.Type().(*types.Tuple).At(0).Type(), names[v])
		} else if tableTuple(v) {
			e.line("var %s struct{value %s;ok bool};_=%s", names[v], v.Type().(*types.Tuple).At(0).Type(), names[v])
		} else if channelTuple(v) {
			e.line("var %s @resultSSA;_=%s", names[v], names[v])
		} else {
			e.line("var %s %s;_=%s", names[v], e.nativeType(v.Type()), names[v])
		}
	}
	e.returnLocals(b)
	if b.metered {
		e.line("budget:=%d;if f.PC!=0{budget--}", instructionBudget)
	}
	if actor {
		if b.unlockGaps {
			e.line("var acted bool")
		}
		if len(b.selectGaps) > 0 {
			e.line("var selected bool")
		}
		if b.closeGate != nil && !b.selectGaps[b.closeGate] {
			// Resuming a handoff starts a fresh step. A send that
			// commits here has acted, so the model parks before close.
			e.line("handed:=s.Wait[c.Actor].done")
		}
		e.line("switch f.PC{case 0:goto B0")
		for _, g := range gates[1:] {
			e.line("case %d:", g.pc)
			if g.caller != nil {
				e.line("caller=f.Caller")
				if b.stack != nil {
					b.stack.restoreCountdown(e, b, b.live[g.at])
				}
			}
			for _, slot := range l.private {
				if b.liveBacking(e, g, slot.id) != "" {
					e.line("%s=f.%s", slot.name(), slot.name())
				}
			}
			for i, v := range g.live {
				if g.slots[i] == nil {
					l.decode(e, v, names[v], "f.Caller."+names[v])
					continue
				}
				src := "f."
				if e.movable(l.refs[v]) {
					src = e.rootSlot(b) + "."
				}
				l.decode(e, v, names[v], src+names[g.slots[i]])
			}
			e.line("goto G%d", g.pc)
		}
		e.line("};panic(\"invalid continuation\")")
	} else {
		e.line("goto B0")
	}
	arg := func(v ssa.Value) string {
		// The fixed setup cannot spawn unregistered actors. Index is
		// the global slot on every resume, including later groups.
		if b.index[v] {
			return "c.Actor"
		}
		if c, ok := v.(*ssa.Const); ok {
			if c.Value == nil && isTime(c.Type()) {
				return pattern("(@st.ModelTime{})")
			}
			if c.IsNil() {
				return "nil"
			}
			return c.Value.ExactString()
		}
		if n, ok := names[v]; ok {
			return n
		}
		fail(fn, nil, "unknown operand")
		return ""
	}
	pc := 0
	seg := b.segments()
	// Resolve the part and its mask together. Touch identifies the changed
	// element only on the steps that actually write the array.
	field := func(ins ssa.Instruction, v ssa.Value, store bool) string {
		if slot, ok := l.copies[ins]; ok {
			return slot.name()
		}
		if slot, ok := l.locals[v]; ok {
			return slot.name() + "[0]"
		}
		if id, ok := b.own[v]; ok {
			return fmt.Sprintf("row.slots.Slot%d", id)
		}
		if id, ok := b.observer.peer[v]; ok {
			b.observer.peerWrite = b.observer.peerWrite || store
			return fmt.Sprintf("s.Actors%s[%d-c.Actor].slots.Slot%d", b.suffix, b.first+1, id)
		}
		if pos, ok := b.observer.addresses[v]; ok && !store {
			return fmt.Sprintf("s.Actors%s[%d].slots.Slot%d", e.lanes.workers.suffix, pos.row, pos.slot)
		}
		if _, cell := b.views[v]; cell {
			fail(fn, ins, "cannot reassign captured view")
		}
		if l.sharedRow(e, b, v) {
			if l.rows[v] != nil {
				l.access(&seg.effects, v, store)
				if store {
					l.touch(e, "a"+arg(v), "0", fmt.Sprint(indexedArray(v.Type()).Len()))
				}
				return "*" + arg(v)
			}
			id := b.captures[v]
			if store {
				seg.effects.write |= 1 << id
				e.line("for i:=range s.W%d{j.Touch(%d,i)}", id, id)
			} else {
				seg.effects.read |= 1 << id
			}
			return fmt.Sprintf("s.W%d", id)
		}
		if _, ok := l.refs[v]; ok {
			if ptr, ok := v.Type().(*types.Pointer); !ok || !e.element(ptr.Elem()) && !registerScalar(ptr.Elem()) {
				fail(fn, ins, "expected array element address")
			}
			l.access(&seg.effects, v, store)
			if store {
				l.touch(e, "a"+arg(v), "0", "1")
			}
			return "*" + arg(v)
		}
		base := v
		a, indexed := v.(*ssa.IndexAddr)
		if indexed {
			base = a.X
		}
		id, ok := b.captures[base]
		if !ok {
			fail(fn, ins, "address outside world")
		}
		if store {
			seg.effects.write |= 1 << id
		} else {
			seg.effects.read |= 1 << id
		}
		if indexed {
			index := runtimeOperand(a.Index, arg)
			if shift := e.arrayShift[id]; shift != 0 {
				index = fmt.Sprintf("(%s)>>%d", index, shift)
			}
			if store {
				e.line("j.Touch(%d,int(%s))", id, index)
			}
			return fmt.Sprintf("s.W%d[%s]", id, index)
		}
		return fmt.Sprintf("s.W%d", id)
	}
	jump := func(from, to *ssa.BasicBlock) {
		if c := b.caller(to); c != nil && to == c.entry {
			e.enterCall(b, c, arg)
			if b.shared != nil {
				return
			}
		}
		pred := slices.Index(to.Preds, from)
		if c := b.caller(from); c != nil && to == c.landing {
			e.deliver(b, c, pred, arg)
			return
		}
		var dst, src []string
		for _, slot := range b.merges[to] {
			d, s := l.move(slot, slot.inputs[pred], arg)
			dst = append(dst, d)
			src = append(src, s)
		}
		for _, ins := range to.Instrs {
			p, ok := ins.(*ssa.Phi)
			if !ok {
				break
			}
			d, s := l.move(p, p.Edges[pred], arg)
			dst = append(dst, d)
			src = append(src, s)
		}
		if len(dst) > 0 {
			e.line("%s=%s", strings.Join(dst, ","), strings.Join(src, ","))
		}
		e.line("goto B%d", to.Index)
	}
	for _, block := range b.blocks {
		if b.shared[block] != nil {
			continue
		}
		seg.active = seg.incoming[block]
		e.line("B%d:", block.Index)
		if b.impossible[block] {
			e.line(`panic("invalid select index")`)
			continue
		}
		for _, ins := range block.Instrs {
			if b.metered {
				e.charge(b, ins)
			}
			if b.omit[ins] {
				continue
			}
			if v, ok := ins.(ssa.Value); ok && (b.index[v] || b.channels[v] != nil && !b.memory[ins].static) {
				continue
			}
			if ctrl, ok := ins.(*callControl); ok && ctrl.Reject != "" {
				msg := AssertionPrefix(ins.Parent(), ins.Pos()) + "unexpected call to " + ctrl.Reject
				e.line("s.Failure=@st.Violation(%q)", msg)
				e.stopOnFailure(b)
				continue
			}
			if _, pause := b.live[ins]; pause {
				if op := b.cond[ins]; op != nil && op.parks() {
					e.parkWait(&seg.effects, op)
				}
				seg.flush(gates)
				pc++
				if op := b.mutex[ins]; op != nil && op.release {
					gates[pc].bypass = seg.active
				}
				if b.selectGaps[ins] {
					gates[pc].bypass = seg.active
					e.line("if !selected{goto G%d}", pc)
				}
				seg.active = map[int]bool{pc: true}
				g := gates[pc]
				if ins == b.closeGate && !b.selectGaps[b.closeGate] {
					e.line("if handed{goto G%d}", pc)
				}
				if ctrl, ok := ins.(*callControl); ok && ctrl.sleep != nil {
					if _, constant := ctrl.sleep.(*ssa.Const); !constant {
						e.line("if %s<=0{goto G%d}", arg(ctrl.sleep), pc)
					}
				}
				e.line("*f=@frame%sSSA{PC:%d,", b.suffix, pc)
				e.saveCaller(b, &g)
				if g.choices != nil {
					e.line("Choices:@st.CheckChoiceCount(%s,%q),", arg(g.choices), site(fn, ins.Pos()))
				}
				for i, v := range g.live {
					if g.slots[i] != nil && !e.movable(l.refs[v]) {
						e.line("%s:%s,", names[g.slots[i]], l.encode(v, arg(v)))
					}
				}
				e.line("}")
				if len(e.sites) > 0 {
					e.line("%s=@roots%sSSA{", e.rootSlot(b), b.suffix)
					if g.caller != nil && b.stack != nil {
						if b.stack.rootCount > 0 {
							e.line("Stack:%s.Stack,", e.rootSlot(b))
						}
						if len(b.stack.callerRoots) > 0 {
							e.line("Caller:%s.Caller,", e.rootSlot(b))
						}
					}
					for _, v := range g.live {
						if e.movable(l.refs[v]) {
							l.save(e, v, arg(v))
						}
					}
					e.line("}")
				}
				for _, slot := range l.private {
					if cond := b.liveBacking(e, g, slot.id); cond != "" {
						e.line("if %s{f.%s=%s}", cond, slot.name(), slot.name())
					}
				}
				if g.comm != nil {
					e.parkChannel(g.comm, arg)
				}
				if ctrl, ok := ins.(*callControl); ok && ctrl.sleep != nil {
					e.deadline("s.Clock.Wake[c.Actor]", arg(ctrl.sleep))
				}
				if b.timerChanges[ins] != nil {
					e.line("s.Clock.Stopping++")
				}
				if op := b.mutex[ins]; op != nil && op.release {
					if !e.locks.TryLocks && op.mode == readLock && e.tracksReaders(op.field) {
						e.line("if acted && s.W%d.owners[c.Actor]==0{return};G%d:", op.field, pc)
					} else {
						e.line("if acted{return};G%d:", pc)
					}
				} else {
					e.line("return;G%d:", pc)
				}
				if access, memory := b.memory[ins]; memory {
					if b.unlockGaps {
						e.line("acted=true")
					}
					if access.static {
						continue
					}
					// Resume at the ordinary load or store. The address
					// and store operand have already been evaluated.
					goto operation
				}
				if b.laneMutex[ins] {
					continue
				}
				if b.timerChanges[ins] != nil {
					e.line("s.Clock.Stopping--")
					goto operation
				}
				if tm := b.timer[ins]; tm != nil {
					e.receiveTimer(tm, arg(ins.(ssa.Value)))
					if b.unlockGaps && b.observesClock(ins) {
						e.line("acted=true")
					}
					continue
				}
				if ctrl, ok := ins.(*callControl); ok {
					if ctrl.sleep != nil {
						e.line("s.Clock.Wake[c.Actor]=0")
					}
					continue
				}
				if op, ok := ins.(*onceEnter); ok {
					seg.effects.read |= 1 << op.field
					seg.effects.write |= 1 << op.field
					e.line("%s=s.W%d==0;if %s {s.W%d=1}", arg(op), op.field, arg(op), op.field)
					continue
				}
				if op := b.atomic[ins]; op != nil {
					e.emitAtomic(&seg.effects, op, ins.(ssa.CallInstruction), arg)
				} else if op := b.cond[ins]; op != nil {
					e.emitCond(&seg.effects, op)
				} else if op := b.wait[ins]; op != nil {
					seg.effects.read |= 1 << op.field
				} else if op := b.mutex[ins]; op != nil {
					switch {
					case op.try:
						e.tryMutex(&seg.effects, op, arg(ins.(*ssa.Call)))
					case op.release:
						e.releaseMutex(&seg.effects, op)
					default:
						e.acquireMutex(&seg.effects, op)
						if !e.locks.TryLocks {
							continue
						}
					}
				} else if ins == b.closeGate {
					e.line("s.W%d.Closed=true", b.builtins[b.closeGate].id)
				} else if g.comm != nil {
					e.resumeChannel(ins, arg)
					if len(b.selectGaps) > 0 && g.comm.receiveOrDefault() {
						// A default arm acts, as does a successful receive.
						// An empty closed channel stays closed.
						result := arg(ins.(*ssa.Select))
						e.line("selected=%s.index<0 || %s.ok", result, result)
					}
				} else {
					x := ins.(*ssa.Call)
					if len(x.Call.Args) == 3 {
						e.line("%s=c.Variant", arg(x))
					} else {
						e.line("%s=true", arg(x))
					}
					// Step and Choose start a fresh step with no visible act.
					continue
				}
				if b.unlockGaps {
					e.line("acted=true")
				}
				continue
			}
			if op, ok := ins.(*onceFinish); ok {
				seg.effects.write |= 1 << op.field
				e.line("s.W%d=2", op.field)
				if b.unlockGaps {
					e.line("acted=true")
				}
				continue
			}
			if op := b.cond[ins]; op != nil {
				e.emitCond(&seg.effects, op)
				if b.unlockGaps && op.kind == condBroadcast {
					e.line("acted=true")
				}
				continue
			}
			if v, ok := ins.(ssa.Value); ok && b.results[v] != nil {
				dst, src := l.move(v, b.results[v], arg)
				e.line("%s=%s", dst, src)
				continue
			}
			if m := b.tables[ins]; m != nil {
				if b.unlockGaps {
					fail(fn, ins, "map operation with observable unlock")
				}
				m.lower(e, l, &seg.effects, ins, arg)
				continue
			}
			if op := b.wait[ins]; op != nil {
				seg.effects.read |= 1 << op.field
				seg.effects.write |= 1 << op.field
				e.line("s.W%d--", op.field)
				if b.unlockGaps {
					e.line("if s.W%d==0{acted=true}", op.field)
				}
				continue
			}
		operation:
			// Guard every operation selected by planFaults, regardless of
			// whether control reaches it directly or through a memory gate.
			if b.guards[ins] {
				e.guardFault(b, ins, arg)
			}
			switch x := ins.(type) {
			case *ssa.DebugRef, *ssa.Phi:
			case *laneRead:
				e.line("%s=s.Actors%s[%s].slots.Slot%d", arg(x), e.lanes.workers.suffix, arg(x.index), x.slot)
			case *laneFold:
				x.lower(e, arg(x))
			case *ssa.Alloc:
				if e.published[x] != nil {
					data := l.fresh(e, &seg.effects, x, arg(x))
					if l.publishedArray(x) {
						e.line("%s=(%s)(%s)", arg(x), e.nativeType(x.Type()), data)
					} else {
						e.line("%s=&%s[0]", arg(x), data)
					}
				}
			case *ssa.MakeSlice:
				data := l.fresh(e, &seg.effects, x, arg(x))
				e.line("%s=%s[:%s]", arg(x), data, runtimeOperand(x.Len, arg))
			case *ssa.Slice:
				l.slice(e, x, arg)
			case *ssa.FieldAddr:
				if l.recordRows[x.X] != nil {
					l.decode(e, x, arg(x), Fragment("@addrSSA{base:@wordSSA(%s+%d)}", arg(x.X), x.Field))
					continue
				}
				e.line("%s=&%s.F%d", arg(x), arg(x.X), x.Field)
				e.line("a%s=a%s", arg(x), arg(x.X))
			case *ssa.IndexAddr:
				if rows := l.recordRows[x]; rows != nil {
					e.line("%s=%d+int(%s)*%d", arg(x), rows.slot, runtimeOperand(x.Index, arg), len(rows.fields[0].fields))
					continue
				}
				if _, ok := l.refs[x]; ok {
					l.index(e, x, arg)
					continue
				}
				if _, ok := b.captures[x.X]; !ok {
					fail(fn, x, "unsupported array")
				}
				for _, g := range gates[1:] {
					if b.live[g.at][x] {
						fail(fn, x, "array address live across a step")
					}
				}
				for _, use := range *x.Referrers() {
					switch use.(type) {
					case *ssa.DebugRef, *ssa.Store, *ssa.UnOp:
					default:
						fail(fn, x, "escaping array address")
					}
				}
				e.line("_=&%s", field(x, x, false))
			case *ssa.UnOp:
				if r, ok := b.views[x.X]; ok && x.Op == token.MUL {
					if r.id < 0 {
						r.load(e, arg(x))
					} else {
						seg.effects.read |= 1 << r.id
						l.decode(e, x, arg(x), fmt.Sprintf("s.W%d", r.id))
					}
					continue
				}
				if x.Op == token.MUL {
					src := field(x, x.X, false)
					if _, ok := x.Type().(*types.Pointer); ok {
						l.decode(e, x, arg(x), pattern("@unpackSSA(")+src+")")
					} else {
						e.line("%s=%s", arg(x), src)
					}
				} else {
					e.line("%s=%s", arg(x), arithmetic(x, arg))
				}
			case *ssa.ChangeType:
				if !registerScalar(x.Type()) || !types.Identical(x.X.Type().Underlying(), x.Type().Underlying()) {
					fail(fn, x, "unsupported register type change")
				}
				e.line("%s=%s", arg(x), arg(x.X))
			case *ssa.Convert:
				// A string conversion copies the elements of the slice.
				// Its descriptor may be private even for a shared array.
				if _, slice := x.X.Type().Underlying().(*types.Slice); slice {
					if _, known := l.refs[x.X]; !known || !types.Identical(x.Type().Underlying(), types.Typ[types.String]) {
						fail(fn, x, "need a known backing for slice-to-string conversion")
					}
					l.access(&seg.effects, x.X, false)
				}
				e.line("%s=%s", arg(x), arithmetic(x, arg))
			case *ssa.BinOp:
				if concatenates(x) {
					if actor {
						e.line("if %s{s.TextLimit=true;*f=@frame%sSSA{PC:-1};return}", textOverflow(x, arg), b.suffix)
					} else if b.predicate {
						e.line("if %s{panic(%s)}", textOverflow(x, arg), concatLimit)
					} else {
						e.line("if %s{return %s}", textOverflow(x, arg), concatLimit)
					}
				}
				if c := b.comparisons[ins]; c != nil {
					e.line("%s=%s", arg(x), c.expression(arg))
				} else {
					e.line("%s=%s", arg(x), arithmetic(x, arg))
				}
			case *readOnlyCondition:
				e.line(`@st.PredicateMisuse(%q,"condition operation in read-only check")`, site(fn, x.Pos()))
			case *ssa.Store:
				if !actor {
					// A script may never evaluate this predicate or
					// take the branch that writes to the captured cell.
					if id, ok := b.captures[x.Addr]; b.predicate && ok && scalar(e.types[id]) {
						e.line(`@st.PredicateMisuse(%q,"invariant changed shared state")`, site(fn, x.Pos()))
						continue
					}
					fail(fn, x, "write in invariant")
				}
				if r := b.views[x.Addr]; r != nil {
					seg.effects.write |= 1 << r.id
					e.line("s.W%d=%s", r.id, l.encode(x.Val, arg(x.Val)))
					continue
				}
				if scalarRow(x.Val.Type()) {
					if load, ok := x.Val.(*ssa.UnOp); !ok || load.Op != token.MUL {
						fail(fn, x, "need a whole array load for row assignment")
					}
				}
				dst := field(x, x.Addr, true)
				if _, ok := x.Val.Type().(*types.Pointer); ok {
					e.line("%s=%s", dst, l.storeEdge(b, x, arg))
				} else {
					e.line("%s=%s", dst, arg(x.Val))
				}
			case *ssa.If:
				if op := b.faults[x]; op != nil {
					e.line("if %s {", faultCondition(op, arg))
				} else {
					e.line("if %s {", arg(x.Cond))
				}
				jump(block, block.Succs[0])
				e.line("}")
				jump(block, block.Succs[1])
			case *ssa.Jump:
				jump(block, block.Succs[0])
			case *ssa.Defer:
				if ch := b.builtins[x]; ch != nil {
					e.line("s.W%d.Closed=true", ch.id)
					if b.unlockGaps {
						e.line("acted=true")
					}
					continue
				}
				// expandDefers placed this release at the exit.
				e.releaseMutex(&seg.effects, b.mutex[x])
				if b.unlockGaps {
					e.line("acted=true")
				}
			case *ssa.Panic:
				if op := b.faults[x]; op != nil {
					e.emitFault(b, op, arg)
				} else {
					e.emitPanic(b, x, arg)
				}
			case *ssa.Extract:
				if n, ok := x.Tuple.(*ssa.Next); ok && b.tables[n] != nil {
					e.line("%s=%s.%s", arg(x), arg(n), []string{"ok", "key", "value"}[x.Index])
				} else if bitPair(x.Tuple) {
					e.line("%s=%s[%d]", arg(x), arg(x.Tuple), x.Index)
				} else if tableTuple(x.Tuple) {
					e.line("%s=%s.%s", arg(x), arg(x.Tuple), []string{"value", "ok"}[x.Index])
				} else {
					e.channelExtract(b, x, arg)
				}
			case *ssa.Call:
				if b.unlockGaps && b.observesClock(x) {
					e.line("acted=true")
				}
				if tm := b.timer[x]; tm != nil {
					e.emitTimer(tm, b.timerChanges[ins], x, arg)
					continue
				}
				if op := b.clockOps[x]; op != noClockOp {
					e.emitClockCall(b, x, op, arg)
					continue
				}
				if leaf, ok := b.leaves[x]; ok {
					var args []string
					for _, v := range x.Call.Args {
						args = append(args, arg(v))
					}
					dst := arg(x)
					if bitPair(x) {
						dst = dst + "[0]," + dst + "[1]"
					}
					e.line("%s=%s(%s)", dst, leaf.name, strings.Join(args, ","))
					continue
				}
				if op := b.atomic[x]; op != nil {
					e.emitAtomic(&seg.effects, op, x, arg)
					continue
				}
				if op := b.mutex[x]; op != nil {
					e.releaseMutex(&seg.effects, op)
					if b.unlockGaps {
						e.line("acted=true")
					}
					continue
				}
				if op := b.formats[x]; op != nil {
					e.emitFormat(op, x, arg)
					continue
				}
				if a, ok := b.assertions[x]; ok {
					e.emitAssertion(b, x, a, arg)
					continue
				}
				if ch := b.builtins[x]; ch != nil {
					switch builtin(x) {
					case "len":
						e.line("%s=int(s.W%d.N)", arg(x), ch.id)
						if b.unlockGaps {
							e.line("acted=true")
						}
					case "cap":
						e.line("%s=%s", arg(x), ch.capacity())
					case "close":
						e.line("s.W%d.Closed=true", ch.id)
						if b.unlockGaps {
							e.line("acted=true")
						}
					}
					continue
				}
				if builtin(x) != "" {
					l.call(e, &seg.effects, x, arg)
					continue
				}
				fail(fn, x, "missing call gate")
			case *ssa.Return:
				if actor {
					// Locks left held by a finished actor become anonymous.
					for _, id := range b.readerIDs {
						seg.effects.write |= 1 << id
						e.line("s.W%d.owners[c.Actor]=0", id)
					}
					if len(e.sites) > 0 {
						e.line("%s=@roots%sSSA{}", e.rootSlot(b), b.suffix)
					}
					e.line("*f=@frame%sSSA{PC:-1};return", b.suffix)
				} else if b.predicate {
					e.line("return %s", arg(x.Results[0]))
				} else {
					e.line("if !%s{return @st.Violation(%s)};return nil", arg(x.Results[0]), strconv.Quote(b.site))
				}
			default:
				fail(fn, ins, fmt.Sprintf("unsupported operation %T", ins))
			}
		}
		seg.flush(gates)
	}
	e.returnDispatch(b)
	e.line("}")
	// A skipped release, close or wait gate runs the rest of its segment under the
	// preceding PC. These conditional gaps only occur in acyclic
	// bodies, so a reverse walk also covers consecutive releases.
	for _, g := range slices.Backward(gates) {
		for prev := range g.bypass {
			gates[prev].read |= g.read
			gates[prev].write |= g.write
		}
	}
	if b.observer.peerWrite {
		// Each gate serves both workers. Either row can change on a
		// resume, including when a pointer survives a pause. The two
		// slot groups follow the world fields in the journal.
		for i := range gates {
			gates[i].write |= 3 << len(e.types)
		}
	}
	if !actor {
		e.checkRead |= gates[0].read
	}
}

func (e *emitter) machine(changeLabels []string, lanes []*laneGroup) {
	if e.clock {
		e.clockCode()
	}
	journal := e.journalAccess()
	if len(e.root.Params) == 2 {
		e.line("type @inputTypeSSA = %s", e.parameter)
		e.line("func @machineSSA(inputSSA @inputTypeSSA) (@st.Machine[@worldSSA],error) {")
	} else {
		e.line("func @machineSSA() @st.Machine[@worldSSA] {")
	}
	if e.dynamicLabels {
		e.actorLabels()
		e.line("m:=@st.Machine[@worldSSA]{Actors:len(@labelsSSA)}")
	} else {
		e.line("m:=@st.Machine[@worldSSA]{Actors:len(@labelsSSA),Site:@siteSSA}")
	}
	for i, t := range e.initVars {
		e.line("var v%d %s; _=v%d", i, t, i)
	}
	for _, line := range e.initCode {
		e.line("%s", line)
	}
	if len(e.groups) == 0 {
		// Input validation and setup errors precede the missing actor diagnostic.
		e.line(`return m,@fmt.Errorf("%%s: scenario registered no actors",%q)}`, site(e.root, e.root.Pos()))
		return
	}
	if e.dynamicLabels {
		e.offers()
	}
	e.line(`
 m.Offer=func(s @worldSSA,id int)(string,int){return @offerSSA(&s,id)}
 m.Resume=func(s @worldSSA,c @st.Choice)@worldSSA{@applySSA(&s,c,nil);return s}`)
	for id := range e.types {
		if ch := e.channels[id]; ch != nil {
			e.initialChannel(ch)
		}
		if lock := e.initialLocks[id]; lock != nil {
			switch lock.mode {
			case plainLock:
				e.line("m.Initial.W%d=true", id)
			case writeLock:
				e.line("m.Initial.W%d.writer=-1", id)
			case readLock:
				e.line("m.Initial.W%d.readers=1", id)
			}
		}
	}
	if e.groupSize != nil {
		b := e.groups[len(e.groups)-1]
		e.line("activeSSA:=%s", e.groupSize.expr)
		e.line(`if activeSSA<1 || activeSSA>%d {return @st.Machine[@worldSSA]{},@fmt.Errorf("%%s: group size %%d outside 1..%d",%q,activeSSA)}`, b.end-b.first, b.end-b.first, b.site)
		e.line("m.Actors=%d+activeSSA", b.first)
		// Inactive slots must look finished to terminal checks.
		e.line("for i:=activeSSA;i<len(m.Initial.Actors%s);i++{m.Initial.%s.PC=-1}", b.suffix, b.frame("i"))
	}
	e.line("@st.BindLabels(&m,@labelsSSA[:m.Actors])")
	if l := e.lanes; l != nil {
		for _, init := range l.initial {
			e.line("m.Initial.Actors%s[%d].slots.Slot%d=%s", l.workers.suffix, init.dst.low, init.dst.field, init.expression())
		}
	}
	for _, init := range e.initialValues {
		if init.dst.element {
			e.line("m.Initial.W%d[%d]=%s", init.dst.field, init.dst.low, init.expression())
		} else {
			e.line("m.Initial.W%d=%s", init.dst.field, init.expression())
		}
	}
	for _, edge := range e.initialEdges {
		e.line("m.Initial.W%d[%d]=@packSSA(@addrSSA{base:%d,off:%d})", edge.dst.field, edge.dst.low, edge.src.field, edge.src.low)
	}
	for _, h := range e.headers {
		h.init(e)
	}
	// Reduction includes the invariant's reads even on a gate that
	// only changes the local frame. The journal only needs actor writes.
	e.line("m.Access=func(s @worldSSA,id int)@st.Access{a:=@accessSSA(&s,id);a.Read|=%d", e.checkRead)
	e.laneAccess()
	e.line("return a}")
	e.line("m.Unstarted=func(s @worldSSA,id int)bool{")
	e.byGroup("id", func(b *body) { e.line("return s.%s.PC==0", b.actorFrame()) })
	if len(e.groups) > 1 {
		e.line("return false")
	}
	e.line("}")
	e.bindConditions()
	if len(e.groups) > 0 && e.groups[0].memory != nil {
		e.bindMemoryHistory()
	}
	e.bindChanges(changeLabels)
	var observers []string
	if e.clock {
		e.line("m.Initial.Clock.Now=1")
		e.line("m.Delay=func(s @worldSSA)@time.Duration{return @delaySSA(&s)};m.ClockAccess=func(@worldSSA)@st.Access{return @st.Access{Unknown:true}}")
		observers = append(observers, pattern("Delay:@delaySSA"))
	}
	if e.needsCheck() {
		e.line("m.Check=func(s @worldSSA)error{return @checkSSA(&s)}")
		observers = append(observers, pattern("Check:@checkSSA"))
	}
	if len(lanes) > 0 {
		observers = append(observers, pattern("Representative:@representativeSSA"))
		e.line("m.Canonical=@canonicalSSA;m.Representative=func(s @worldSSA,id int)bool{return @representativeSSA(&s,id)}")
		for _, l := range lanes {
			transfers := "nil"
			if e.hasChannels() {
				transfers = pattern("@transferIDsSSA")
			}
			pinned := "nil"
			if l.pins {
				pinned = pattern("@pinnedSSA")
			}
			e.line("@st.BindLanes(&m,%d,%d,%s,%s)", l.first, l.n, transfers, pinned)
		}
	}
	if e.canBlock() {
		e.line("m.Terminal=func(s @worldSSA)error{return @terminalSSA(&s)}")
		observers = append(observers, pattern("Terminal:@terminalSSA"))
	}
	if len(observers) > 0 {
		e.line("m.BindObservers(@st.Observers[@worldSSA]{%s})", strings.Join(observers, ","))
	}
	e.line(`
 m.Mutation=&@st.Mutation[@worldSSA]{
 Offer:@offerSSA, ApplyTracked:@applySSA,
 Apply:func(s *@worldSSA,c @st.Choice){@applySSA(s,c,nil)},
 Access:%s,
 Bind:func(j *@st.Journal,s *@worldSSA){`, journal)
	// Collection can rewrite a whole backing, including elements
	// outside the recorded scalar writes. Journal it as one value.
	// A scalar pair also needs only one lookup as a value, while
	// the array tree interns both leaves and their parent.
	for i, t := range e.types {
		a, array := t.(*types.Array)
		small := array && scalar(a.Elem()) && e.arrayLen(i, a) <= 2
		if array && !small && !e.collected(i) && !e.traced(i) {
			e.line("@st.TrackArray(j,s.W%d[:])", i)
		} else {
			e.line("@st.TrackPart(j,&s.W%d)", i)
		}
	}
	if e.lanes != nil && e.lanes.workers.observer.peerWrite {
		name := e.lanes.workers.suffix
		e.line("for i:=range s.Actors%s{@st.TrackPart(j,&s.Actors%s[i].slots)}", name, name)
	}
	if len(e.sites) > 0 {
		e.line("@st.TrackPart(j,&s.Roots)")
	}
	if e.hasChannels() {
		e.line("@st.TrackPart(j,&s.Wait)")
	}
	if e.timeAdd {
		e.line("@st.TrackPart(j,&s.TimeLimit)")
	}
	if e.concat {
		e.line("@st.TrackPart(j,&s.TextLimit)")
	}
	if e.metered {
		e.line("@st.TrackPart(j,&s.InstructionLimit)")
	}
	if e.assertions {
		e.line("@st.TrackPart(j,&s.Failure)")
	}
	if e.panics {
		e.line("@st.TrackPart(j,&s.Panic)")
	}
	if e.clock {
		e.line("@st.TrackPart(j,&s.Clock)")
	}
	for _, b := range e.groups {
		if b.observer.peerWrite {
			e.line("for i:=range s.Actors%s{@st.TrackPart(j,&s.Actors%s[i].frame)}", b.suffix, b.suffix)
		} else if e.groupSize != nil && b == e.groups[len(e.groups)-1] {
			e.line("for i:=range activeSSA{@st.TrackPart(j,&s.Actors%s[i])}", b.suffix)
		} else {
			e.line("for i:=range s.Actors%s{@st.TrackPart(j,&s.Actors%s[i])}", b.suffix, b.suffix)
		}
	}
	if len(e.root.Params) == 2 {
		e.line("}}; return m,nil}")
	} else {
		e.line("}}; return m}")
	}
}

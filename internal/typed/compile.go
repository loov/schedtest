// Package typed compiles a scenario and its helpers to ordinary Go.
// The generated state can be copied at any choice. It has no dependencies
// on the compiler, the source files or a runtime representation of SSA.
package typed

import (
	"bytes"
	"fmt"
	"go/constant"
	"go/format"
	"go/scanner"
	"go/token"
	"go/types"
	"path/filepath"
	"slices"

	codegen "github.com/loov/schedtest/internal/compiler"
	"github.com/loov/schedtest/internal/compiler/flow"
	"golang.org/x/tools/go/ssa"
)

// Config controls stack capacity and scheduling between memory accesses.
type Config struct {
	SameError    codegen.ErrorIdentity
	Controls     []codegen.CallControl
	Intrinsic    func(*ssa.Function) bool
	Replacements map[*ssa.Function]*ssa.Function
	Locks        codegen.LockObservations
	Globals      []codegen.Global
	Invariant    *ssa.Function
	Operands     func(*ssa.Function) (*flow.Order, error)
	Depth        int
	SharedMemory bool
	Source       func(token.Position) string
	AllowStruct  func(*types.Named) bool
	PanicType    func(types.Type) string
}

// Compile emits declarations for a comparable snapshot named name. The
// Init method sets up captured cells. Resume runs until the next choice
// or return. Depth bounds the number of pending helper calls.
func (cfg Config) Compile(setup *ssa.Function, name string) ([]byte, error) {
	if !token.IsIdentifier(name) || name == "_" || types.Universe.Lookup(name) != nil {
		return nil, fmt.Errorf("invalid snapshot name")
	}
	c, err := cfg.prepare(setup, name, false)
	if err != nil {
		return nil, err
	}
	return format.Source(c.emit())
}

func (cfg Config) prepare(setup *ssa.Function, name string, linked bool) (*compiler, error) {
	depth := cfg.Depth
	if depth < 1 || depth == int(^uint(0)>>1) {
		return nil, fmt.Errorf("invalid snapshot depth")
	}
	lib := setup.Prog.ImportedPackage("github.com/loov/schedtest")
	if lib == nil {
		return nil, at(setup, setup.Pos(), "missing schedtest import")
	}
	method := func(typ, name string) types.Object {
		obj := lib.Pkg.Scope().Lookup(typ)
		if obj == nil {
			return nil
		}
		m, _, _ := types.LookupFieldOrMethod(types.NewPointer(obj.Type()), false, lib.Pkg, name)
		return m
	}
	start, step, choose := method("Scenario", "Go"), method("Actor", "Step"), method("Actor", "Choose")
	fatal, index, group := method("Actor", "Fatal"), method("Actor", "Index"), method("Scenario", "Group")
	if start == nil || step == nil || choose == nil || fatal == nil || index == nil || group == nil {
		return nil, at(setup, setup.Pos(), "missing schedtest actor methods")
	}
	c := &compiler{sameError: cfg.SameError, intrinsic: cfg.Intrinsic, concrete: map[ssa.Value]types.Type{}, methods: map[*ssa.Call]*ssa.Function{}, linked: linked, replacements: cfg.Replacements,
		operands: cfg.Operands, ordered: map[*ssa.BasicBlock][]ssa.Instruction{}, moved: map[ssa.Instruction]*ssa.BasicBlock{},
		gaps: map[ssa.Instruction]bool{}, comm: map[ssa.Instruction]*communication{}, pkg: setup.Pkg, limit: depth, direct: map[*ssa.Call]leafCall{}, allow: cfg.AllowStruct, panicType: cfg.PanicType, handles: map[ssa.Value]bool{},
		once: onceMethods(setup.Prog), rw: rwMutexMethods(setup.Prog), cond: condMethods(setup.Prog), group: groupMethods(setup.Prog), mutex: mutexMethods(setup.Prog), blocked: map[int]*cell{},
		memory: cfg.SharedMemory, gates: map[ssa.Instruction]bool{}, name: name + "Actor", world: name, depth: depth, index: index,
		step: step, choose: choose, fatal: fatal, fatalf: method("Actor", "Fatalf"), named: method("Actor", "ChooseNamed"),
		options: map[ssa.Instruction][]string{}, dynamic: map[ssa.Instruction]ssa.Value{},
		omit: map[ssa.Instruction]bool{}, failures: map[*ssa.Call]assertion{},
		actors:    map[*ssa.Function]bool{},
		callbacks: map[ssa.Value]*ssa.Function{},
		vars:      make(map[ssa.Value]string),
		blocks:    make(map[*ssa.BasicBlock]int),
		calls:     make(map[*ssa.Function][]*ssa.Call),
		pc:        make(map[ssa.Instruction]int),
	}
	// Analysis includes branches skipped by the initializer. A try in
	// any branch makes the corresponding release phases observable.
	if len(cfg.Controls) > 0 {
		c.controls = map[*ssa.Call]string{}
		for _, op := range cfg.Controls {
			c.controls[op.Call] = op.Reject
		}
	}
	c.mutex.observable = cfg.Locks.TryLocks
	c.rw.observable = cfg.Locks.TryWriter
	if pkg := setup.Prog.ImportedPackage("time"); pkg != nil {
		c.sleep = pkg.Pkg.Scope().Lookup("Sleep")
	}
	if err := c.order(setup); err != nil {
		return nil, err
	}
	if err := c.setup(setup, cfg, start, group, map[types.Object]condition{
		method("Scenario", "Invariant"):  invariantCheck,
		method("Scenario", "Predicate"):  predicateCheck,
		method("Scenario", "Cover"):      coverCheck,
		method("Scenario", "Eventually"): eventualCheck,
		method("Scenario", "LeadsTo"):    responseCheck,
	}); err != nil {
		return nil, err
	}
	for i := 0; i < len(c.functions); i++ {
		if err := c.scan(c.functions[i]); err != nil {
			return nil, err
		}
	}
	if err := c.bindEnvironments(); err != nil {
		return nil, err
	}
	if err := c.resolveReferences(); err != nil {
		return nil, err
	}
	if err := c.validateBackings(); err != nil {
		return nil, err
	}
	if err := c.validateLocals(); err != nil {
		return nil, err
	}
	if err := c.resolveChannels(); err != nil {
		return nil, err
	}
	if err := c.mapParameters(); err != nil {
		return nil, err
	}
	if err := c.finishNodes(); err != nil {
		return nil, err
	}
	c.packArrays()
	c.depth = c.stackDepth()
	c.metered = c.needsMeter()
	c.planRows()
	for ins, use := range c.mutex.uses {
		if v := use.cell; v.indexValue != nil && !c.privateColumn(v.backing) {
			return nil, at(ins.Parent(), ins.Pos(), "need an actor-owned mutex column")
		}
	}
	if cfg.Locks.Holders {
		if err := c.localReleases(); err != nil {
			return nil, err
		}
	}
	if err := c.validateOnce(); err != nil {
		return nil, err
	}
	for _, read := range c.operandChecks {
		if !c.stableMapRead(read) && (c.memory || c.lanes == nil || !c.stableRowRead(read)) {
			return nil, at(read.Parent(), read.Pos(), "operand requires a runtime order check")
		}
	}
	if c.lanes != nil && !c.lanes.exchange && len(c.ops) > 0 {
		return nil, at(setup, setup.Pos(), "need interchangeable workers for channel lanes")
	}
	if c.mutex.observable {
		for _, g := range c.offers {
			if c.cond.park[g.ins] != 0 {
				return nil, at(g.ins.Parent(), g.ins.Pos(), "observable condition locker release")
			}
		}
	}
	c.planUnlocks()
	c.planWriters()
	if err := c.planReaders(); err != nil {
		return nil, err
	}
	if c.suspends {
		for _, x := range c.exits {
			c.pc[x] = c.newPC()
		}
	}
	c.live = c.liveAcross()
	if err := c.validateTimers(c.live); err != nil {
		return nil, err
	}
	return c, nil
}

type offer struct {
	ins   ssa.Instruction
	pc    int
	label string
	count int
}

type compiler struct {
	nodes                nodePlan
	operandChecks        []ssa.Instruction
	slots                map[*ssa.FreeVar]int64
	misuses              map[ssa.Instruction]string
	closing              map[*ssa.Defer]*channel
	dynamicBuffer        bool
	zeroInput            bool
	dynamicLabels        bool
	sameError            codegen.ErrorIdentity
	controls             map[*ssa.Call]string
	bits                 bool
	intrinsic            func(*ssa.Function) bool
	maps                 []*table
	mapOps               map[ssa.Instruction]*table
	concrete             map[ssa.Value]types.Type
	methods              map[*ssa.Call]*ssa.Function
	replacements         map[*ssa.Function]*ssa.Function
	formats              codegen.Formats
	timers               []*timer
	timerOps             map[ssa.Instruction]*timer
	timerReceive         map[ssa.Instruction]*timer
	timerSlots           int
	live                 map[ssa.Instruction]liveSet
	instant              *types.Named
	clockOps             map[*ssa.Call]codegen.ClockOp
	cleanups             []*ssa.Function
	cleanupChoice        bool
	stackedLocals        bool
	sleep                types.Object
	clock                bool
	once                 onceOps
	groups               []actorGroup
	groupSize            string
	groupStart           int
	frame                fields
	usesIndex            bool
	prints               bool
	elements             int64
	tracked              map[*cell]int
	lastPC               int
	cond                 condOps
	inputType            string
	initVars             []types.Type
	initCode             []string
	operands             func(*ssa.Function) (*flow.Order, error)
	ordered              map[*ssa.BasicBlock][]ssa.Instruction
	moved                map[ssa.Instruction]*ssa.BasicBlock
	appends              map[*ssa.Call][]*ssa.Store
	growing              map[*cell]int
	gaps                 map[ssa.Instruction]bool
	channels             []*channel
	channelParams        map[*ssa.Parameter]*channel
	arrayParams          map[*ssa.Parameter]*cell
	ops                  []*communication
	comm                 map[ssa.Instruction]*communication
	constants            map[ssa.Value]*ssa.Const
	payload, textPayload bool
	boxes                map[ssa.Value]bool
	optional             map[ssa.Value]bool
	slotTargets          map[*cell]*cell
	boxTypes             []types.Type
	recoverValues        bool
	levels               map[*ssa.Function]int
	metered              bool
	pkg                  *ssa.Package
	limit                int
	leaves               []*ssa.Function
	direct               map[*ssa.Call]leafCall
	allow                func(*types.Named) bool
	panicType            func(types.Type) string
	handles              map[ssa.Value]bool
	callbacks            map[ssa.Value]*ssa.Function
	dispatch             map[*ssa.Call][]*ssa.Function
	alternatives         map[ssa.Value][]*ssa.Function
	storedCallbacks      map[*cell][]*ssa.Function
	receivers            map[ssa.Value]*receivers
	factories            map[*ssa.Function]*closureFactory
	origins              map[ssa.Value]*ssa.Call
	environments         map[ssa.Value]*ssa.Function
	deferred             []*ssa.Defer
	deferredCalls        map[*ssa.Defer]deferredCall
	recoveries           map[*ssa.Function]recovery
	suspends             bool
	exits                []*ssa.RunDefers
	mutex                mutexOps
	rw                   rwMethods
	group                groupOps

	blocked                            map[int]*cell
	memory                             bool
	gates                              map[ssa.Instruction]bool
	cells                              map[ssa.Value]*cell
	refs                               references
	views                              viewPlan
	shared                             []*cell
	locals                             []*cell
	localOwners                        []*ssa.Alloc
	tables                             []*captureTable
	lanes                              *lanes
	observers                          map[*ssa.Function]bool
	checkCost                          map[*ssa.Function]int
	checkHelpers                       []*ssa.Function
	checks                             []check
	actors                             map[*ssa.Function]bool
	entries                            []entry
	world                              string
	index                              types.Object
	out                                bytes.Buffer
	faults                             []fault
	name                               string
	depth                              int
	step, choose, fatal, fatalf, named types.Object
	choiceCounts                       map[ssa.Value]int
	options                            map[ssa.Instruction][]string
	choiceArrays                       map[ssa.Instruction]*cell
	maxNames                           int
	dynamic                            map[ssa.Instruction]ssa.Value
	linked                             bool
	omit                               map[ssa.Instruction]bool
	failures                           map[*ssa.Call]assertion
	functions                          []*ssa.Function
	blocks                             map[*ssa.BasicBlock]int
	vars                               map[ssa.Value]string
	values                             []ssa.Value
	pc                                 map[ssa.Instruction]int
	calls                              map[*ssa.Function][]*ssa.Call
	offers                             []offer
}

func at(fn *ssa.Function, pos token.Pos, why string) error {
	if !pos.IsValid() {
		pos = fn.Pos()
	}
	return &scanner.Error{Pos: fn.Prog.Fset.Position(pos), Msg: why}
}

func literal(x ssa.Value) (string, bool) {
	v, _ := x.(*ssa.Const)
	v = normalized(v)
	if v == nil || v.Value == nil || v.Value.Kind() != constant.String {
		return "", false
	}
	return constant.StringVal(v.Value), true
}

func (c *compiler) resultType(t types.Type) bool { return registerType(t) || c.valueRecord(t) }

func registerType(t types.Type) bool { return scalar(t) || codegen.IsTime(t) }
func scalar(t types.Type) bool       { return wordScalar(t) || textType(t) }
func textType(t types.Type) bool     { return types.Identical(t.Underlying(), types.Typ[types.String]) }

func wordScalar(t types.Type) bool {
	b, ok := t.Underlying().(*types.Basic)
	return ok && b.Info()&(types.IsBoolean|types.IsInteger) != 0 && b.Info()&types.IsUntyped == 0
}

// An ignored result still executes its call, but needs no local.
func (c *compiler) variable(v ssa.Value) {
	for _, use := range *v.Referrers() {
		// Yield and reject still evaluate their arguments, but the
		// configured operation itself reads none of the results.
		if call, ok := use.(*ssa.Call); ok {
			if _, controlled := c.controls[call]; controlled {
				continue
			}
		}
		if _, index := use.(*ssa.IndexAddr); index && c.omit[use] {
			continue
		}
		if c.misuses[use] != "" || len(c.containing(use)) == 0 {
			continue
		}
		if _, cell := v.(*ssa.Alloc); cell && c.nodes.values[v] == nil && !c.refs.values[v] && (c.views.pool == nil || c.views.pool.alloc != v) {
			_, read := use.(*ssa.UnOp)
			_, field := use.(*ssa.FieldAddr)
			if (!read && !field) || use.Block() == v.Parent().Recover {
				continue
			}
		}
		if _, debug := use.(*ssa.DebugRef); !debug {
			c.vars[v] = fmt.Sprintf("v%d", len(c.values))
			c.values = append(c.values, v)
			return
		}
	}
	c.vars[v] = "_"
}

func (c *compiler) scan(fn *ssa.Function) error {
	if len(fn.Blocks) == 0 {
		return at(fn, fn.Pos(), "missing actor body")
	}
	if err := c.selectArrays(fn); err != nil {
		return err
	}
	if err := c.order(fn); err != nil {
		return err
	}
	c.prune(fn)
	if err := c.bindPublishedJoins(fn); err != nil {
		return err
	}
	for _, base := range fn.FreeVars {
		if n, ok := c.slots[base]; ok && !c.nodeTable(base, n) && !c.referenceSlots(base, n) && !c.privateSlots(base, n) && !c.sharedSlots(base, n) {
			return at(fn, base.Pos(), "need an allocation private to each group member")
		}
	}
	for _, b := range fn.Blocks {
		for _, ins := range c.code(b) {
			if a, ok := ins.(*ssa.Alloc); ok && !c.refs.slots[a] {
				c.bindPointer(a)
			}
			if field, ok := ins.(*ssa.FieldAddr); ok {
				c.address(field)
			}
		}
	}
	if err := c.planDefers(fn); err != nil {
		return err
	}
	// A private variadic literal can be folded before scanning its storage.
	for _, b := range fn.Blocks {
		for _, ins := range c.code(b) {
			x, ok := ins.(*ssa.Call)
			if !ok || x.Call.StaticCallee() == nil {
				continue
			}
			if _, controlled := c.controls[x]; controlled {
				continue
			}
			if c.linked {
				if err := c.formats.Plan(c.pkg.Pkg, x, c.omit); err != nil {
					return at(fn, x.Pos(), err.Error())
				}
			}
			if c.named != nil && x.Call.StaticCallee().Object() == c.named {
				c.literalChoice(x)
				continue
			}
			if op := x.Call.StaticCallee().Object(); op == c.fatal || c.fatalf != nil && op == c.fatalf {
				if err := c.assertion(x); err != nil {
					return err
				}
			}
		}
	}
	for _, p := range fn.Params {
		if c.resultType(p.Type()) || c.concrete[p] != nil || c.alternatives[p] != nil || c.receivers[p] != nil {
			c.variable(p)
		}
	}
	for _, b := range fn.Blocks {
		if c.skipRecovery(b) {
			continue
		}
		c.blocks[b] = len(c.blocks)
		for _, ins := range c.code(b) {
			if x, ok := ins.(*ssa.Call); ok {
				if reject, controlled := c.controls[x]; controlled {
					if c.observers[fn] {
						return at(fn, x.Pos(), "configured call in check")
					}
					for _, use := range *x.Referrers() {
						if _, debug := use.(*ssa.DebugRef); !debug {
							return at(fn, x.Pos(), "result of configured call must be discarded")
						}
					}
					if reject == "" {
						c.pause(x, "yield", 1)
						c.omit[x] = true
					} else {
						c.failures[x] = assertion{text: codegen.AssertionPrefix(fn, x.Pos()) + "unexpected call to " + reject}
					}
					continue
				}
			}
			if k, ok := c.sameError.Fold(ins, c.comparisonTarget); ok {
				if k != nil {
					if c.constants == nil {
						c.constants = map[ssa.Value]*ssa.Const{}
					}
					c.constants[ins.(ssa.Value)] = k
				}
				c.omit[ins] = true
				continue
			}
			if ok, err := c.mapOperation(ins); ok {
				if err != nil {
					return err
				}
				continue
			}
			if ok, err := c.timerOperation(ins); err != nil {
				return err
			} else if ok {
				continue
			}
			if communicationOp(ins) {
				if err := c.communicate(ins); err != nil {
					return err
				}
				continue
			}
			if c.omit[ins] {
				continue
			}
			switch x := ins.(type) {
			case *ssa.MakeClosure:
				if err := c.bindClosure(x); err != nil {
					return err
				}
				c.omit[x] = true
				continue
			case *ssa.Defer:
				if slices.Contains(c.deferred, x) {
					if r := c.recoveries[fn]; r.d == x {
						if r.dest != nil && (c.cells[r.dest] == nil || !c.cells[r.dest].local) {
							return at(fn, x.Pos(), "need an actor-local recovery result")
						}
					} else if deferredClose(x) {
						ch := c.channel(x.Call.Args[0])
						if ch == nil || ch.bindings != nil {
							return at(fn, x.Pos(), "need a fixed deferred channel")
						}
						ch.closes = true
						if c.closing == nil {
							c.closing = map[*ssa.Defer]*channel{}
						}
						c.closing[x] = ch
					} else if lit, ok := x.Call.Value.(*ssa.MakeClosure); ok {
						if err := c.cleanupBody(x, lit); err != nil {
							return err
						}
					}
					continue
				}
			case *ssa.RunDefers:
				if len(c.deferred) > 0 {
					c.exits = append(c.exits, x)
					continue
				}
			case *ssa.ChangeType:
				if scalar(x.Type()) && scalar(x.X.Type()) {
					c.variable(x)
					continue
				}
				if ch := c.channel(x.X); ch != nil {
					c.cells[x] = &cell{typ: x.Type(), ch: ch}
					continue
				}
			case *ssa.Convert:
				if wordScalar(x.X.Type()) && wordScalar(x.Type()) || c.stringView(x) {
					c.variable(x)
					continue
				}
			case *ssa.Phi:
				if c.environmentJoin(x) || c.viewJoin(x) || c.choiceView(x) || c.pointerJoin(x) || c.elementJoin(x) || c.callbackJoin(x) || c.receiverJoin(x) {
					continue
				}
				if c.resultType(x.Type()) {
					c.variable(x)
					continue
				}
			case *ssa.TypeAssert:
				if c.canUnbox(x) {
					continue
				}
			case *ssa.Extract:
				_, assertion := x.Tuple.(*ssa.TypeAssert)
				_, call := x.Tuple.(*ssa.Call)
				if call && (c.cells[x] != nil || c.views.values[x] || c.callbacks[x] != nil) {
					continue
				}
				tuple, _ := x.Tuple.(ssa.Instruction)
				if c.comm[tuple] != nil && signal(x.Type()) {
					continue
				}
				if (assertion || call || c.comm[tuple] != nil || c.mapOps[tuple] != nil) && c.resultType(x.Type()) {
					c.variable(x)
					continue
				}
			case *ssa.Slice:
				if c.view(x) || c.elementView(x) || c.discardedSlice(x) || c.reslice(x) {
					continue
				}
			case *ssa.IndexAddr:
				if c.viewIndex(x) || c.indexAddress(x) {
					continue
				}
			case *ssa.Alloc:
				if codegen.UnusedReceiver(x, c.callee) != nil && c.valueRecord(x.Type().(*types.Pointer).Elem()) {
					c.omit[x] = true
					continue
				}
				if c.privateScalar(x) {
					c.variable(x)
					continue
				}
				if c.recordLocal(x) || c.copyLocal(x) || c.freshResult(x) || c.nodeAlloc(x) || c.actorLocal(x) {
					continue
				}
			case *ssa.Store:
				if choices := c.storedCallbacks[c.cells[x.Addr]]; choices != nil {
					if !slices.Equal(choices, c.alternatives[x.Val]) {
						return at(fn, x.Pos(), "need the original callback selection")
					}
					c.access(x, "write")
					continue
				}
				if h := c.views.captures[x]; h != nil {
					v := c.cells[x.Val]
					if v == nil || !v.array || v.indexValue != nil || v.length != nil || v.backing == nil || v.backing.indexValue != nil {
						return at(fn, x.Pos(), "need a stable slice for a local capture")
					}
					h.target = v
					c.omit[x] = true
					c.access(x, "write")
					continue
				}
				if k := c.nodeSlot(x.Addr); k != nil {
					if n, ok := x.Val.(*ssa.Const); (!ok || !n.IsNil()) && c.nodes.values[x.Val] != k {
						return at(fn, x.Pos(), "need a reference to a linked record")
					}
					c.access(x, "write")
					continue
				}
				if c.refs.slots[x.Addr] {
					c.refs.stores = append(c.refs.stores, x)
					c.access(x, "write")
					continue
				}
				if h := c.views.headers[c.cells[x.Addr]]; h != nil {
					if !c.viewStore(h, x) {
						return at(fn, x.Pos(), "need a stable slice assignment")
					}
					c.access(x, "write")
					continue
				}
				if a := c.slotBacking(x.Addr); a != nil {
					if !c.slotStore(a, x) {
						return at(fn, x.Pos(), "need one scalar target for pointer slots")
					}
					continue
				}
				if c.localVariable(x.Addr) {
					continue
				}
				if call, ok := x.Val.(*ssa.Call); ok && c.appends[call] != nil {
					c.access(x, "write")
					continue
				}
				if c.cells[x.Addr] != nil && (registerType(x.Val.Type()) || rowValue(x.Val.Type()) && c.vars[x.Val] != "") {
					c.access(x, "write")
					continue
				}
			case *ssa.UnOp:
				if choices := c.storedCallbacks[c.cells[x.X]]; choices != nil && x.Op == token.MUL {
					c.bindAlternatives(x, choices)
					c.access(x, "read")
					continue
				}
				if k := c.nodeSlot(x.X); k != nil && x.Op == token.MUL {
					if !c.nodeValue(x, k) {
						return at(fn, x.Pos(), "unsupported linked record use")
					}
					c.access(x, "read")
					continue
				}
				if c.observers[fn] && c.refs.slots[x.X] && c.tableSlot(x.X) {
					return at(fn, x.Pos(), "need an immutable pointer table entry in a check")
				}
				if c.loadView(x) || x.Op == token.MUL && c.refs.slots[x.X] && c.slotUses(x, true) && c.bindReference(x) {
					c.access(x, "read")
					continue
				}
				if a := c.slotBacking(x.X); a != nil && x.Op == token.MUL && c.optionalPointer(x, c.slotTargets[a]) {
					continue
				}
				if v := c.cells[x.X]; x.Op == token.MUL && v != nil && v.handle {
					c.handles[x] = true
					c.omit[x] = true
					c.access(x, "read")
					continue
				}
				if cell := c.cells[x.X]; x.Op == token.MUL && cell != nil && cell.target != nil {
					if cell.target.tryReaders != "" {
						call, ok := singleUser(x).(*ssa.Call)
						if !ok || call.Call.Value != x || c.observers[fn] || c.lanes != nil {
							return at(fn, x.Pos(), "need a direct call to the registered try method")
						}
						c.usesIndex = true
					}
					if choices := cell.target.byActor; choices != nil {
						if c.observers[fn] || c.lanes != nil || len(choices) != len(c.entries) {
							return at(fn, x.Pos(), "need a fixed actor registration for callback selection")
						}
						c.usesIndex = true
						c.bindAlternatives(x, choices)
						c.access(x, "read")
						continue
					}
					c.cells[x] = cell.target
					if fn := cell.target.body.fn; fn != nil {
						c.callbacks[x] = fn
					}
					if cell.target.length != nil {
						for _, use := range *x.Referrers() {
							if call, ok := use.(*ssa.Call); ok && (lengthOf(call) || c.appends[call] != nil) {
								c.variable(x)
								break
							}
						}
					}
					c.access(x, "read")
					continue
				}
				if x.Op == token.MUL && c.readRecord(x) {
					c.access(x, "read")
					c.variable(x)
					continue
				}
				if c.localVariable(x.X) {
					c.variable(x)
					continue
				}
				if x.Op == token.MUL && c.cells[x.X] != nil && c.cells[x.X].local && emptyInterface(x.Type()) {
					c.access(x, "read")
					c.box(x)
					continue
				}
				if x.Op == token.MUL && c.cells[x.X] != nil && (registerType(x.Type()) || rowValue(x.Type())) {
					c.access(x, "read")
					c.variable(x)
					continue
				}
				if scalar(x.X.Type()) && (x.Op == token.NOT || x.Op == token.SUB || x.Op == token.XOR) {
					c.variable(x)
					continue
				}
			case *ssa.Field:
				if c.valueRecord(x.X.Type()) {
					c.variable(x)
					continue
				}
			case *ssa.FieldAddr:
				if k := c.nodes.values[x.X]; k != nil {
					if !c.nodeField(x, k) {
						return at(fn, x.Pos(), "need direct access to a linked field")
					}
					continue
				}
				v := c.address(x)
				if v == nil {
					return at(fn, x.Pos(), "need a fixed record field")
				}
				if v.register != nil && v.field == "" {
					if scalar(v.typ) {
						v.field = c.expr(v.register)
					} else if v.target = c.cells[v.register]; v.target == nil {
						return at(fn, x.Pos(), "need a checked element address")
					}
				}
				continue
			case *ssa.Return:
				for _, v := range x.Results {
					if _, ok := v.Type().Underlying().(*types.Slice); ok {
						if _, ok := c.viewOperand(v); !ok {
							return at(fn, x.Pos(), "need a stable slice return")
						}
					}
				}
				continue
			case *ssa.DebugRef, *ssa.If, *ssa.Jump:
				continue
			case *ssa.BinOp:
				if x.Op == token.EQL || x.Op == token.NEQ {
					if c.nodes.compare(x) || c.compareReferences(x) {
						c.variable(x)
						continue
					}
					if v := nilOperand(x); c.nullableReference(v) || c.boxes[v] {
						c.variable(x)
						continue
					}
					if _, ptr := x.X.Type().Underlying().(*types.Pointer); ptr && c.cells[x.X] != nil && c.cells[x.X] == c.cells[x.Y] {
						if c.constants == nil {
							c.constants = map[ssa.Value]*ssa.Const{}
						}
						c.constants[x] = ssa.NewConst(constant.MakeBool(x.Op == token.EQL), x.Type())
						c.omit[x] = true
						continue
					}
					switch {
					case c.boxes[x.X] && c.boxes[x.Y] && literalComparison(x),
						c.concrete[x.X] != nil && types.Identical(c.concrete[x.X], c.concrete[x.Y]),
						c.valueRecord(x.X.Type()) && types.Identical(x.X.Type(), x.Y.Type()):
						c.variable(x)
						continue
					}
				}
				if plainBinary(x) || c.linked && x.Op == token.ADD && textType(x.Type()) {
					c.variable(x)
					continue
				}
				if !c.observers[fn] && scalar(x.X.Type()) && scalar(x.Y.Type()) {
					switch x.Op {
					case token.SHL, token.SHR, token.QUO, token.REM:
						c.variable(x)
						continue
					}
				}
			case *ssa.MakeInterface:
				if comparisonBox(x) {
					c.box(x)
					continue
				}
				if c.valueRecord(x.X.Type()) {
					c.concrete[x] = x.X.Type()
					c.variable(x)
					continue
				}
				if c.address(x) != nil || c.panicBox(x) {
					continue
				}
			case *ssa.ChangeInterface:
				if codegen.NilPanicOperand(x) {
					c.omit[x] = true
					continue
				}
			case *ssa.Panic:
				if box, ok := x.X.(*ssa.MakeInterface); ok && c.panicBox(box) || codegen.IsNilPanic(x) {
					continue
				}
			case *ssa.Call:
				if err := c.call(fn, x); err != nil {
					return err
				}
				continue
			}
			return at(fn, ins.Pos(), fmt.Sprintf("unsupported typed instruction %T", ins))
		}
	}
	return nil
}

func (c *compiler) isChoice(x *ssa.Call) bool {
	fn := x.Call.StaticCallee()
	return fn != nil && fn.Object() == c.choose
}

func (c *compiler) call(fn *ssa.Function, x *ssa.Call) error {
	if targets := c.alternatives[x.Call.Value]; targets != nil {
		return c.callSelected(x, targets)
	}
	if r := c.receivers[x.Call.Value]; r != nil && x.Call.IsInvoke() {
		return c.selectMethod(x, r)
	}
	if x.Call.IsInvoke() && c.concrete[x.Call.Value] != nil && !c.resolveMethod(x) {
		return at(fn, x.Pos(), "need a direct concrete method")
	}
	if extremum(x) != "" {
		c.variable(x)
		return nil
	}
	target := c.callee(x)
	if target == x.Call.Value && codegen.BitCall(x) {
		c.bits = true
		if scalar(x.Type()) {
			c.variable(x)
		}
		return nil
	}
	args := c.arguments(x)
	if _, _, ok := c.formats.Lookup(x); ok {
		c.variable(x)
		return nil
	}
	if _, ok := c.failures[x]; ok {
		// A load of a captured actor handle becomes known during the
		// scan, after the assertion's variadic arguments were folded.
		if !c.handles[args[0]] || c.observers[fn] {
			return at(fn, x.Pos(), "need an assertion by the current actor")
		}
		return nil
	}
	if kind, label, _ := c.atomicOp(x); kind != "" {
		if c.observers[fn] {
			if kind != "Load" {
				return at(fn, x.Pos(), "atomic write in scenario check")
			}
		} else {
			c.pause(x, label, 1)
		}
		if scalar(x.Type()) {
			c.variable(x)
		}
		return nil
	}
	if sliceCopy(x) {
		if !c.planCopy(x) {
			return at(fn, x.Pos(), "need fixed slice operands for copy")
		}
		return nil
	}
	if c.appends[x] != nil {
		if v := c.cells[args[0]]; v != nil && v.length != nil {
			store, ok := singleUser(x).(*ssa.Store)
			if !ok || c.cells[store.Addr] == nil || c.cells[store.Addr].target != v {
				return at(fn, x.Pos(), "need an in-place header update")
			}
			c.variable(x)
		} else if !c.planGrowth(x, args[0]) {
			return at(fn, x.Pos(), "need a bounded append to an actor view")
		}
		return nil
	}
	if c.viewSize(x) != 0 {
		c.variable(x)
		return nil
	}
	if lengthOf(x) {
		if textType(args[0].Type()) {
			c.variable(x)
			return nil
		}
		if base := c.cells[args[0]]; base != nil && base.length != nil {
			c.variable(x)
			return nil
		}
	}
	if op, ch := c.channelBuiltin(x); ch != nil {
		if op == types.Universe.Lookup("close") {
			if c.observers[fn] {
				return at(fn, x.Pos(), "close in scenario check")
			}
			if ch.bindings != nil {
				return at(fn, x.Pos(), "need a single channel for close")
			}
			ch.closes = true
			c.pause(x, "close", 1)
			c.gaps[x] = true
		} else {
			c.variable(x)
		}
		return nil
	}
	if _, ok := c.size(x); ok {
		return nil
	}
	if c.readerView(x) != nil {
		c.omit[x] = true
		return nil
	}
	if !c.observers[fn] && c.mutexCall(x) {
		return nil
	}
	if target == nil || c.actors[target] {
		return at(fn, x.Pos(), "need a direct helper call")
	}
	if op := codegen.ClockOperation(x); op != 0 {
		if op.CanFail() && c.observers[fn] {
			return at(fn, x.Pos(), "time addition in scenario check")
		}
		if c.clockOps == nil {
			c.clockOps = map[*ssa.Call]codegen.ClockOp{}
		}
		c.clockOps[x] = op
		c.variable(x)
		return nil
	}
	pkg := functionPackage(target)
	if pkg == c.pkg && c.getter(x, target) {
		return nil
	}
	if pkg == c.pkg && arithmeticLeaf(target) {
		return c.leaf(x)
	}
	if c.observers[fn] {
		return c.checkCall(x, target)
	}
	if c.observers[target] {
		return at(fn, x.Pos(), "helper shared between actor and scenario check")
	}
	if c.sleep != nil && target.Object() == c.sleep {
		c.clock = true
		c.pause(x, "wake", 1)
		return nil
	}
	if c.once.do != nil && target.Object() == c.once.do {
		return c.onceCall(x)
	}
	if c.groupCall(x) || c.condCall(x) {
		return nil
	}
	named := c.named != nil && target.Object() == c.named
	if (target.Object() == c.step || target.Object() == c.choose || named || target.Object() == c.index) && !c.handles[args[0]] {
		return at(fn, x.Pos(), "need a direct call with the current actor")
	}
	if target.Object() == c.index {
		c.usesIndex = true
		c.variable(x)
		return nil
	}
	if target.Object() == c.step || target.Object() == c.choose || named {
		label, ok := literal(args[1])
		if !ok {
			return at(fn, x.Pos(), "need a constant label")
		}
		count := 1
		if c.options[x] != nil {
			count = len(c.options[x])
		} else if named {
			if err := c.choiceArray(x); err != nil {
				return err
			}
			count = len(c.choiceArrays[x].members)
		} else if target.Object() == c.choose {
			if n, ok := args[2].(*ssa.Const); ok {
				v, ok := constant.Int64Val(normalized(n).Value)
				if !ok || v <= 0 || int64(int(v)) != v {
					return at(fn, x.Pos(), "need a positive choice count")
				}
				count = int(v)
			} else {
				c.dynamic[x] = args[2]
				count = 0
			}
		}
		// The choice index fits in [0,count). Only a fixed count can
		// bound a saved result or a recursive countdown.
		if target.Object() != c.step && c.dynamic[x] == nil {
			if c.choiceCounts == nil {
				c.choiceCounts = make(map[ssa.Value]int)
			}
			c.choiceCounts[x] = count
		}
		c.pause(x, label, count)
	} else {
		if _, closure := x.Call.Value.(*ssa.MakeClosure); len(target.FreeVars) != 0 && !closure && c.callbacks[x.Call.Value] == nil {
			return at(fn, x.Pos(), "need a known closure environment")
		}
		if pkg != c.pkg || target.Signature.Variadic() {
			return at(fn, x.Pos(), "need a non-variadic package helper")
		}
		for i, p := range target.Params {
			if a, ok := args[i].(*ssa.Alloc); i == 0 && ok && c.omit[a] && codegen.UnusedReceiver(a, c.callee) == target {
				continue
			}
			if _, ok := p.Type().Underlying().(*types.Signature); ok {
				if !c.bindFunction(p, args[i]) {
					return at(fn, x.Pos(), "need a single callback target")
				}
				continue
			}
			if c.handles[args[i]] && types.Identical(p.Type(), c.functions[0].Params[0].Type()) {
				c.handles[p] = true
				continue
			}
			if _, slice := p.Type().Underlying().(*types.Slice); slice && (c.views.values[p] || c.views.values[args[i]] || returnsView(target)) {
				if _, ok := c.viewOperand(args[i]); !ok || !c.bindView(p) {
					return at(fn, x.Pos(), "need a stable slice parameter")
				}
				continue
			}
			if v := c.cells[args[i]]; v != nil && v.length == nil {
				if v.table != nil && v.table.local != nil {
					if !c.mapArgument(p, v.table) {
						return at(fn, x.Pos(), "need a read-only local map parameter")
					}
					continue
				}
				if c.referenceParam(p, i, args[i]) {
					c.captureReference(p)
					if !c.bindReference(p) {
						return at(fn, x.Pos(), "need a stable pointer parameter")
					}
					continue
				}
				if v.indexValue != nil {
					if !c.bindElement(p, v) {
						return at(fn, x.Pos(), "need an element of a single backing array")
					}
					continue
				}
				if prior := c.cells[p]; prior != nil && prior.ch != nil && v.ch != nil && c.bindChannel(p, prior.ch, v.ch) {
					continue
				}
				if old := c.cells[p]; c.concrete[p] != nil || old != nil && old != v {
					if old != nil && (c.bindArray(p, old, v) || c.bindMaps(p, old.table, v.table)) {
						continue
					}
					return at(fn, x.Pos(), "helper argument names different cells")
				}
				c.cells[p] = v
				continue
			}
			if !registerType(p.Type()) && !c.bindRecord(p, args[i]) {
				return at(fn, x.Pos(), "need scalar arguments or fixed cell addresses")
			}
		}
		for i := range target.Signature.Results().Len() {
			r := target.Signature.Results().At(i)
			if !c.resultType(r.Type()) && !c.aliasResult(x, target, i) && !c.elementResult(x, target) && !c.closureResult(x, target, i) && !c.referenceResult(x, target, i) && !c.viewResult(x, target, i) {
				return at(fn, x.Pos(), "need scalar, record, element or fixed closure results")
			}
		}
		if err := c.linkCall(x); err != nil {
			return err
		}
	}
	if c.resultType(x.Type()) {
		c.variable(x)
	}
	return nil
}

func (c *compiler) linkCall(x *ssa.Call) error {
	for _, body := range c.targets(x) {
		if c.observers[body] || c.actors[body] {
			return at(x.Parent(), x.Pos(), "need a helper body separate from checks and actors")
		}
		if !slices.Contains(c.functions, body) {
			c.functions = append(c.functions, body)
		}
		if !slices.Contains(c.calls[body], x) {
			c.calls[body] = append(c.calls[body], x)
		}
	}
	c.pc[x] = c.newPC()
	return nil
}

func (c *compiler) newPC() int {
	c.lastPC++
	return c.lastPC
}

func (c *compiler) pause(ins ssa.Instruction, label string, count int) {
	pc := c.newPC()
	c.pc[ins] = pc
	c.gates[ins] = true
	c.offers = append(c.offers, offer{ins, pc, label, count})
}

func (c *compiler) access(ins ssa.Instruction, kind string) {
	if c.memory && !c.observers[ins.Parent()] {
		var addr ssa.Value
		switch x := ins.(type) {
		case *ssa.Store:
			addr = x.Addr
		case *ssa.UnOp:
			addr = x.X
		}
		if v := c.cells[addr]; v != nil && v.private {
			return
		}
		c.pause(ins, kind, 1)
	}
}

// Instantiated functions and their nested literals can lack Pkg.
// Follow the enclosing declaration back to the source package.
func functionPackage(fn *ssa.Function) *ssa.Package {
	for ; fn != nil; fn = fn.Parent() {
		if fn.Pkg != nil {
			return fn.Pkg
		}
		if decl := fn.Origin(); decl != nil && decl.Pkg != nil {
			return decl.Pkg
		}
	}
	return nil
}

// A forwarded function value needs no runtime slot if all callers
// supply the same body and its capture bindings have been checked.
func (c *compiler) bindFunction(dst, src ssa.Value) bool {
	if choices := c.alternatives[src]; choices != nil {
		p, ok := dst.(*ssa.Parameter)
		if !ok || c.callbacks[dst] != nil || !types.Identical(dst.Type().Underlying(), src.Type().Underlying()) {
			return false
		}
		if bound := c.alternatives[p]; bound != nil {
			return slices.Equal(bound, choices)
		}
		if _, started := c.blocks[p.Parent().Blocks[0]]; started {
			return false
		}
		c.alternatives[p] = choices
		return true
	}
	fn := c.functionBody(src)
	if fn == nil || functionPackage(fn) != c.pkg || !types.Identical(dst.Type().Underlying(), fn.Signature.Underlying()) {
		return false
	}
	prev := c.callbacks[dst]
	choices := c.alternatives[dst]
	if choices == nil && (prev == nil || prev == fn) {
		c.callbacks[dst] = fn
		return true
	}

	// A second caller can supply another callback, possibly to a
	// forwarding helper. Use the same selector as a function phi so
	// it survives ordinary calls, returns and suspension.
	p, ok := dst.(*ssa.Parameter)
	if !ok || fn.Signature.Variadic() {
		return false
	}
	if _, started := c.blocks[p.Parent().Blocks[0]]; started {
		return false
	}
	if choices == nil {
		choices = []*ssa.Function{prev}
	}
	for _, target := range []*ssa.Function{choices[0], fn} {
		if c.replacements[target] != nil || c.intrinsic != nil && c.intrinsic(target) {
			return false
		}
	}
	if !slices.Contains(choices, fn) {
		choices = append(choices, fn)
	}
	if c.alternatives == nil {
		c.alternatives = map[ssa.Value][]*ssa.Function{}
	}
	delete(c.callbacks, dst)
	c.alternatives[p] = choices
	return true
}

func (c *compiler) functionBody(src ssa.Value) *ssa.Function {
	switch v := src.(type) {
	case *ssa.Function:
		return v
	case *ssa.MakeClosure:
		if !c.omit[v] {
			return nil
		}
		fn, _ := v.Fn.(*ssa.Function)
		return fn
	}
	return c.callbacks[src]
}

func (c *compiler) targets(x *ssa.Call) []*ssa.Function {
	if fns := c.dispatch[x]; fns != nil {
		return fns
	}
	return []*ssa.Function{c.callee(x)}
}

func (c *compiler) callee(call *ssa.Call) *ssa.Function {
	if op := c.once.calls[call]; op.callback != nil {
		return op.callback
	}
	if choices := c.dispatch[call]; choices != nil {
		return choices[0]
	}
	if fn := c.callbacks[call.Call.Value]; fn != nil {
		return fn
	}
	// Resolve only the original declaration. A separate replacement
	// of the implementation applies to its own call sites.
	fn := call.Call.StaticCallee()
	if actual := c.methods[call]; actual != nil {
		fn = actual
	}
	if impl := c.replacements[fn]; impl != nil {
		return impl
	}
	return fn
}

func (c *compiler) comparisonTarget(x *ssa.Call) *ssa.Function {
	if _, controlled := c.controls[x]; controlled {
		return nil
	}
	return c.callee(x)
}

func instructionSite(ins ssa.Instruction) string {
	pos := ins.Parent().Prog.Fset.Position(ins.Pos())
	return fmt.Sprintf("%s:%d", filepath.Base(pos.Filename), pos.Line)
}

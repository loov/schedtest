package schedtest

import (
	"encoding/binary"
	"fmt"
	"go/types"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/loov/schedtest/internal/runtime/memory"

	"golang.org/x/tools/go/ssa"
	"golang.org/x/tools/go/types/typeutil"
)

// modelExecution holds the intern tables and snapshots shared by every image in
// one search.
type modelExecution struct {
	// Keep the original diagnostic hooks so recording can defer changes
	// to the non-moving history replay unless the caller replaced either.
	snapshotChanges func(ModelState, ModelState) []Change
	replayHistory   func([]Event) []WaitEdge

	capturesTest   bool // prepare permits only testing.T handles as free variables
	projectedPanic *any // only on the private replay used by ReplayNative
	// asymmetric tells why a search dropped the symmetry reduction, so that
	// later ones do not start with it.
	asymmetric string
	// laneWords is the buffer of laneIDs.
	laneWords     []int64
	fullCopy      func() Machine[ModelState]
	backings      map[backing]*backing
	scratchWords  []byte
	scratchRanges []object
	scratchDirty  []int64 // scratch words written since the last reset

	directLimit   int   // instruction budget when no shared access can park a block
	runAddr       int64 // opaque Scheduler embedded in Scenario
	historyAddr   int64
	contextRoot   int64
	contextTail   int64 // heap word pointing to the last live context
	nilPanicValue int64 // shared *runtime.PanicNilError interface
	closedDone    int64 // shared channel for contexts canceled before Done
	indexed       *lanes
	reference     bool
	retained      int64
	analysis
	executionConfig
	mu              sync.RWMutex
	scratch         []byte
	parts, frameKey []int64
	delta           []int64
	frameRefs       map[int64][]heapRef
	objectLayouts   map[int64][]object
	localLayouts    map[int64][]object
	trace           traceBuffers
	continuations   map[int64][]frame
	actorIDs        map[actorKey]uint32
	typeNames       map[*types.Named]string
	savedActors     []thread
	words           arena[int64]
	frames          arena[frame]
	inputs          arena[registerInput]
	funcs           map[*ssa.Function]*function
	list            []*function
	deferred        []deferredOperation
	strings         map[string]int64
	text            []string
	textBytes       int64
	tuples          map[string]int64

	// values holds interned word lists, such as slice headers, by ID.
	values        [][]int64
	receivers     map[*ssa.Global]int64
	receiverWords map[int64]bool // addresses in receivers
	globalValues  map[*ssa.Global]int64
	keyLayouts    map[types.Type][]keyKind
	sentinels     map[*ssa.Global]int64
	implements    map[implementsKey]bool
	states        snapshotIndex
	copies        []*image // full-copy reference runner
	actorCount    int
	views         [2]snapshotView
	recent        int
	pages         memory.Store
	transitions   []transitionCheck
	predicates    map[string]int64
	goals         []string
	eventually    int64
	responses     []responseCheck
	checks        []int64
	checkSites    []string // file:line reported when the check fails
	typeChecks    []typeCheck
	entryLabels   []string
	setupChildren map[int]bool // go statements executed during setup
	groups        []group
	sources       map[string][]string
	labels        map[int64]string
	fixed         []object         // setup descriptors shared by all layouts
	comparisons   []wordComparison // one per setup word in ModelCompare
	fixedTimers   int
	fixedEnd      int64
	roots         []rootCell
	rootMask      []uint64 // marks the words of roots, see image.heapTouched
	// closedStates marks the states whose collection the next step can
	// skip, indexed by state ID. See image.closed.
	closedStates []bool
	traceKinds   map[*types.TypeName]traceKind
	traceLayouts map[types.Type]traceLayout
	layouts      map[types.Type]int64
	identical    typeutil.Map // canonical types, see canonical
	layoutCount  int64
	assertions   []assertionPanic
}

// Even a single step can create many different short strings. Keep the
// total retained contents bounded independently of the size of one value.
const maxInternedText = 4 * maxText

// str interns a Go string for use in registers and heap words.
func (p *modelExecution) str(s string) int64 {
	checkText("a string", int64(len(s)))
	return p.internText(s, false)
}

// Diagnostics can include a maximum-size value and its location. They
// must remain reportable even when the program ran out of string space.
func (p *modelExecution) internText(s string, diagnostic bool) int64 {
	if id, ok := p.strings[s]; ok {
		return id
	}
	if !diagnostic {
		if int64(len(s)) > maxInternedText-p.textBytes {
			panic(limitation("interned strings exceed model allocation limit"))
		}
		p.textBytes += int64(len(s))
	}
	id := int64(len(p.text))
	p.text = append(p.text, s)
	p.retained += int64(len(s))
	p.strings[s] = id
	return id
}

// key encodes words in a reusable buffer for comparison with interned string
// keys.
func (p *modelExecution) key(v []int64) []byte {
	p.scratch = slices.Grow(p.scratch[:0], len(v)*8)[:len(v)*8]
	data := p.scratch
	for i, x := range v {
		binary.LittleEndian.PutUint64(data[i*8:], uint64(x))
	}
	return data
}

// pack interns immutable aggregates, slice headers, closures and return
// tuples. A nil slice has ID zero while an empty non-nil slice has a header.
func (p *modelExecution) pack(xs ...int64) int64 {
	k := p.key(xs)
	if id, ok := p.tuples[string(k)]; ok {
		return id
	}
	id := int64(len(p.values))
	p.retained += int64(2 * len(k))
	p.tuples[string(k)] = id
	p.values = append(p.values, p.words.save(xs))
	return id
}

// image captures the heap, actors and logical clock at one point in a
// schedule.
type image struct {
	log *history
	*modelExecution
	flat      []int64
	peer      *image
	mismatch  string
	tree      memory.Image
	objects   []object // allocations since setup, or all objects while setup runs
	size      int64
	actors    []thread
	now       int64
	timers    []timer
	violation bool
	misused   bool // failure comes from an invalid use of the scenario API
	limited   bool // failure is a model limitation, see limit
	failure   string
	panicType string // dynamic payload of an escaping panic, for replay and minimization
	tracking  *Access
	// moved reports whether the last collection moved or dropped an
	// object below stepBase, the heap size when the step began, so
	// addresses recorded before the step no longer hold.
	moved    bool
	stepBase int64
	// uncounted is the part of size that the allocation limit ignores.
	// The history replay never collects, so it sets this to the garbage
	// that the search dropped before each step.
	uncounted int64
	// exactWords, with tracking, collects word addresses instead of
	// hashing them into tracking's bit sets.
	exactWords *wordSet
	// lastLayout is the object layout ID the last collection returned.
	lastLayout int64
	// closed reports that the last collection found every dynamic object
	// reachable from heap roots, with the same live words, before it
	// looked at actors and timers. The collection cleared every word the
	// heap does not keep, so an actor that keeps more of an object only
	// keeps zeros. heapTouched reports that the step since then allocated
	// or wrote a root word or a dynamic object. A closed image that is not
	// touched collects to itself and stays closed.
	closed, heapTouched bool
}

// thread holds an actor's call stack and the conditions for resuming it.
type thread struct {
	started, builtin    bool
	removing            bool // the winning context cancel still has to remove the child
	frameID             int64
	wake                int64
	frames              []frame
	stack               []int64
	gate                string
	stopsTimer          bool // the gap at gate is before a call with the flag stopsTimer
	mutex, cond, signal int64
	join                int64
	variants            int
	// held packs the locks the actor holds, when analysis.holders is set:
	// a mutex or RWMutex write lock by its address and a read lock by the
	// negated address.
	held int64
	// savedKey and savedID cache the last actorID result. A fork copies
	// them, so an actor that did not run skips the map lookup.
	savedKey actorKey
	savedID  uint32
}

// frame holds a call's instruction position, registers, locals and deferred
// work.
type frame struct {
	*function
	pc     int
	regs   []int64
	defers []int64
	base   int
	locals []object
	cas    int64 // interface observed by a pending atomic.Value.CompareAndSwap
	// unwind is set while the frame runs its deferred calls because of a
	// panic or runtime.Goexit, see Executor.unwind.
	unwind unwinding
	// panicValue is the value recover returns while the frame panics.
	panicValue int64
	// panicText is the string ID of the failure an unrecovered panic
	// reports.
	panicText int64
}

// clone copies the stack and expands any saved registers for execution.
func (t thread) clone() thread {
	saved := t.frameID != 0
	t.frameID = 0
	t.frames = slices.Clone(t.frames)
	for i := range t.frames {
		f := &t.frames[i]
		if saved {
			f.regs = f.keep[f.pc].Restore(f.regs, len(f.slots))
		} else {
			f.regs = slices.Clone(f.regs)
		}
		f.defers = slices.Clone(f.defers)
		f.locals = slices.Clip(f.locals)
	}
	t.stack = slices.Clone(t.stack)
	return t
}

// fork prepares a successor for actor id, sharing unchanged state in the paged
// runner.
func (s *image) fork(id int) *image {
	if s.flat != nil {
		return s.copyAll()
	}
	s.mustBeSealed()
	n := *s
	n.objects = slices.Clip(s.objects)
	n.actors = slices.Clone(s.actors)
	if id >= 0 {
		n.actors[id] = s.actors[id].clone()
	}
	n.timers = slices.Clone(s.timers)
	return &n
}

// mustBeSealed rejects copying an image with uncommitted page writes. The
// copy would share the dirty pages and each side would see the other's
// stores.
func (s *image) mustBeSealed() {
	if s.tree.Pending() {
		panic(limitation("internal error: fork of an image with uncommitted writes"))
	}
}

// save retains only registers live across this gate. Different continuations
// can share values, deferred calls and local storage.
func (p *modelExecution) save(t *thread) {
	// Empty components of a continuation use ID zero. Unlike a Go
	// slice, a stack or defer list has no distinct non-nil empty state.
	var stack int64
	if len(t.stack) != 0 {
		stack = p.pack(t.stack...)
	}
	t.stack = p.values[stack]
	// Only the actor itself can change its gate, wake time and
	// variant count. Include them once in the saved continuation.
	key := append(p.frameKey[:0], stack, boolWord(t.started), boolWord(t.builtin), boolWord(t.removing), boolWord(t.stopsTimer), t.wake, p.str(t.gate), int64(t.variants))
	for i := range t.frames {
		f := &t.frames[i]
		regs := p.saveRegisters(f)
		var defers int64
		if len(f.defers) != 0 {
			defers = p.pack(f.defers...)
		}
		f.regs = p.values[regs]
		f.defers = p.values[defers]
		var pending int64
		if f.unwind != 0 || f.cas != 0 {
			pending = p.pack(int64(f.unwind), f.panicValue, f.panicText, f.cas)
		}
		key = append(key, f.id, int64(f.pc), int64(f.base), p.saveLocals(f), regs, defers, pending)
	}
	p.frameKey = key
	// Other schedules often reach the same call with the same stack.
	// Compare the entire continuation before borrowing its saved frames.
	// Waits can change independently, so actorID still checks savedKey.
	if len(t.frames) != 0 {
		f := t.top()
		if id := f.keep[f.pc].lastActor; id != 0 {
			prev := &p.savedActors[id-1]
			if slices.Equal(p.values[prev.frameID], key) {
				t.frameID, t.frames = prev.frameID, prev.frames
				t.savedKey, t.savedID = prev.savedKey, id
				return
			}
		}
	}
	t.frameID = p.pack(key...)
	if shared := p.continuations[t.frameID]; shared != nil {
		t.frames = shared
	} else {
		p.retained += bytesOf(t.frames)
		// Copy the live frames. Popped frames in the backing array
		// may still refer to locals.
		t.frames = p.frames.save(t.frames)
		p.continuations[t.frameID] = t.frames
	}
}

// seal commits the heap and suspended frames and returns the heap layout ID.
func (s *image) seal() int64 {
	layout := s.collect()
	// The collector's own writes do not count against the next step.
	s.heapTouched = false
	s.commitPages()
	for i := range s.actors {
		t := &s.actors[i]
		if t.frameID == 0 && len(t.frames) > 0 {
			s.save(t)
		}
	}
	return layout
}

const stackBase = 1 << 40
const maxWords = memory.MaxWords

// alloc reserves consecutive words and returns the first address.
func (s *image) alloc(size int64) int64 {
	limit := int64(maxWords)
	if s.modelExecution != nil && s.heapLimit != 0 {
		limit = s.heapLimit
	}
	if size < 0 || size > limit-(s.size-s.uncounted) {
		panic(limitation("model allocation limit exceeded"))
	}
	base := s.size
	s.size += size
	s.heapTouched = true
	if s.flat != nil {
		s.flat = append(s.flat, make([]int64, size)...)
	}
	return base
}

// Load reads a word from the actor stack or modeled heap.
// Pointers are word offsets. A fork shares the heap without copying it.
// An address holds only until the step ends: the collector then moves
// objects allocated after setup and rewrites every reference to them,
// keeping offsets within an object.
func (v *Executor) Load(addr int64) int64 {
	if addr >= stackBase {
		if addr-stackBase >= int64(len(v.t.stack)) {
			panic(limitation("internal error: invalid stack read"))
		}
		return v.t.stack[addr-stackBase]
	}
	if addr == 0 {
		panic(nilDereference)
	}
	if addr < 0 || addr >= v.size {
		panic(limitation("internal error: invalid memory read"))
	}
	if v.work != nil && v.work.record != nil {
		v.work.record.touch(addr)
	}
	if addr < int64(len(v.scratchWords)) && v.scratchWords[addr] == 1 {
		panic(fmt.Sprintf("read of Scratch word %d before overwrite", addr))
	}
	if v.tracking != nil {
		if v.exactWords != nil {
			// Words allocated by this step are private to it until
			// it stores their address into an older word.
			if addr < v.stepBase {
				v.exactWords.reads = append(v.exactWords.reads, addr)
			}
		} else {
			v.tracking.Read |= resourceBit(addr)
		}
	}
	if v.log != nil {
		v.log.after(v.log.writes[addr])
	}
	return v.load(addr)
}

// Store writes a word to the actor stack or modeled heap.
func (v *Executor) Store(addr, x int64) {
	if addr >= stackBase {
		if addr-stackBase >= int64(len(v.t.stack)) {
			panic(limitation("internal error: invalid stack write"))
		}
		v.t.stack[addr-stackBase] = x
		return
	}
	if addr == 0 {
		panic(nilDereference)
	}
	if w := v.work; w != nil && addr >= 0 && addr < int64(len(w.starts)) && w.owner[addr] != w.actor {
		group := w.group[addr]
		w.changed[group] = true
		if w.starts[group] {
			w.conflict = true
		}
	}
	if v.mode == inInvariant || v.mode == inContract && addr < v.contract {
		panic(misuse(v.readOnly() + " changed shared state"))
	}
	if addr < 0 || addr >= v.size {
		panic(limitation("internal error: invalid memory write"))
	}
	if v.receiverWords[addr] {
		panic("write to global receiver")
	}
	if v.work != nil && v.work.record != nil {
		v.work.record.touch(addr)
	}
	if addr < int64(len(v.scratchWords)) && v.scratchWords[addr] != 0 {
		if v.scratchWords[addr] == 1 {
			v.scratchDirty = append(v.scratchDirty, addr)
		}
		v.scratchWords[addr] = 2
	}
	if v.tracking != nil {
		if v.exactWords != nil {
			if addr < v.stepBase {
				v.exactWords.writes = append(v.exactWords.writes, addr)
			}
		} else {
			v.tracking.Write |= resourceBit(addr)
		}
	}
	if v.log != nil {
		v.log.writes[addr] = v.log.event.Step
		if _, ok := v.log.old[addr]; !ok {
			v.log.old[addr] = v.load(addr)
		}
	}
	v.store(addr, x)
}

// special returns the qualified name of a type from a package with
// model-specific handling.
func special(t types.Type) string {
	if n, ok := types.Unalias(t).(*types.Named); ok && n.Obj().Pkg() != nil {
		switch path := n.Obj().Pkg().Path(); path {
		case "runtime/trace", "syscall", "sync", "sync/atomic", "testing", "time", "context", "github.com/loov/schedtest":
			return path + "." + n.Obj().Name()
		}
	}
	return ""
}

// isSpecial reports whether special(t) == path+"."+name without building
// the string.
func isSpecial(t types.Type, path, name string) bool {
	n, ok := types.Unalias(t).(*types.Named)
	return ok && n.Obj().Pkg() != nil && n.Obj().Pkg().Path() == path && n.Obj().Name() == name
}

// specialKind looks up specialKinds[special(t)] without building the
// name, since width asks for every struct and array on every step.
func specialKind(t types.Type) (traceKind, bool) {
	n, ok := types.Unalias(t).(*types.Named)
	if !ok || n.Obj().Pkg() == nil {
		return 0, false
	}
	var buf [64]byte
	key := append(append(append(buf[:0], n.Obj().Pkg().Path()...), '.'), n.Obj().Name()...)
	k, ok := specialKinds[string(key)]
	return k, ok
}

// specialKinds lists the types the model keeps in one word and how the
// collector traces that word. Actor and Scenario are handles that the
// scenario only reaches through pointers.
var specialKinds = map[string]traceKind{
	"runtime.TypeAssertionError": traceScalar, // Index into modelExecution.assertions.
	"sync/atomic.Value":          traceBox,

	"sync/atomic.Pointer":     traceAddress,
	"runtime/trace.Task":      traceAddress,
	"sync.copyChecker":        traceAddress, // Cond remembers its address on first use.
	"sync.notifyList":         traceScalar,  // Waiters live on their actors.
	"sync.Map":                traceAddress,
	"sync.Locker":             traceAddress,
	"context.Context":         traceAddress,
	"context.CancelFunc":      traceAddress,
	"context.CancelCauseFunc": traceAddress,

	"sync/atomic.Bool":    traceScalar,
	"sync/atomic.Int32":   traceScalar,
	"sync/atomic.Int64":   traceScalar,
	"sync/atomic.Uint32":  traceScalar,
	"sync/atomic.Uint64":  traceScalar,
	"sync/atomic.Uintptr": traceScalar,
	"testing.T":           traceScalar,
	"sync.Counter":        traceScalar,
	"sync.Mutex":          traceScalar,
	"sync.WaitGroup":      traceScalar,
	"sync.Once":           traceScalar,
	"sync.RWMutex":        traceScalar,
	"time.Time":           traceScalar,

	"github.com/loov/schedtest.History":   traceScalar,
	"github.com/loov/schedtest.Scheduler": traceScalar,
	"github.com/loov/schedtest.Actor":     traceHandle,
	"github.com/loov/schedtest.Scenario":  traceHandle,
}

// opaqueLayout reports whether a value has a private representation.
// Also keep library internals such as the fields of time.Timer hidden.
func opaqueLayout(t types.Type) (traceKind, bool) {
	if k, ok := specialKind(t); ok {
		return k, true
	}
	return traceUnderlying, isSpecial(t, "time", "Timer") || isSpecial(t, "time", "Ticker")
}

func opaqueType(t types.Type) bool {
	_, opaque := opaqueLayout(t)
	return opaque
}

// width counts the words occupied by a value of t in memory.
func width(t types.Type) int64 {
	// Other types take one word, special or not. Skip building the
	// special name for them, since slice operations ask on every step.
	switch u := t.Underlying().(type) {
	case *types.Struct:
		if k, ok := specialKind(t); ok && k != traceHandle {
			return 1
		}
		return max(1, offset(u, u.NumFields()))
	case *types.Array:
		if k, ok := specialKind(t); ok && k != traceHandle {
			return 1
		}
		size := width(u.Elem())
		if u.Len() > maxWords/size {
			panic(limitation("array exceeds model allocation limit"))
		}
		return max(1, u.Len()*size)
	}
	return 1
}

// offset counts the words preceding field in the model's struct layout.
func offset(t *types.Struct, field int) int64 {
	var n int64
	for i := range field {
		n += width(t.Field(i).Type())
		if n > maxWords {
			panic(limitation("struct exceeds model allocation limit"))
		}
	}
	return n
}

// aggregate gives zero-filled memory the same identity as the SSA zero
// constant for its struct or array.
func (v *Executor) aggregate(data []int64) int64 {
	for _, x := range data {
		if x != 0 {
			return v.pack(data...)
		}
	}
	return 0
}

// read loads a typed value, packing multiword data into a register.
func (v *Executor) read(addr, n int64) int64 {
	if n == 1 {
		return v.Load(addr)
	}
	var buf [16]int64
	data := buf[:]
	if n > int64(len(buf)) {
		data = make([]int64, n)
	}
	data = data[:n]
	for i := range data {
		data[i] = v.Load(addr + int64(i))
	}
	return v.aggregate(data)
}

// write expands a register value into n words at addr.
func (v *Executor) write(addr, n, x int64) {
	if n == 1 {
		v.Store(addr, x)
		return
	}
	for i := range n {
		var item int64
		if x != 0 {
			item = v.values[x][i]
		}
		v.Store(addr+i, item)
	}
}

// part extracts a field or element from a packed aggregate.
func (v *Executor) part(x, total, start, n int64) int64 {
	if x == 0 || total == 1 {
		return x
	}
	if n == 1 {
		return v.values[x][start]
	}
	return v.aggregate(v.values[x][start : start+n])
}

func historyArgs(root *ssa.Function) *types.TypeList {
	return historySignature(root.Signature)
}

func historySignature(sig *types.Signature) *types.TypeList {
	// A receiver occupies the first SSA parameter but is separate
	// from the declared parameters in the signature.
	i := 1
	if sig.Recv() != nil {
		i = 0
	}
	if sig.Params().Len() <= i {
		return nil
	}
	ptr, ok := types.Unalias(sig.Params().At(i).Type()).(*types.Pointer)
	if !ok || !isSpecial(ptr.Elem(), "github.com/loov/schedtest", "History") {
		return nil
	}
	return types.Unalias(ptr.Elem()).(*types.Named).TypeArgs()
}

// historyLayout checks the source types against the test binary before
// decoding calls by field offset. An overlay can change either argument.
func (p *modelExecution) historyLayout(root *ssa.Function) bool {
	args := historyArgs(root)
	if args.Len() != len(p.historyTypes) {
		return false
	}
	for i, t := range p.historyTypes {
		if !p.sameType(args.At(i), t) {
			return false
		}
	}
	return true
}

// initialize creates the initial program and heap for a scenario.
func (run executionConfig) initialize(root *ssa.Function, flat bool, a analysis) *image {
	p := &modelExecution{
		executionConfig: run,
		reference:       flat,
		capturesTest:    len(root.FreeVars) != 0,
		analysis:        a,
		funcs:           map[*ssa.Function]*function{},
		frameRefs:       make(map[int64][]heapRef),
		objectLayouts:   make(map[int64][]object),
		localLayouts:    make(map[int64][]object),
		continuations:   make(map[int64][]frame),
		actorIDs:        make(map[actorKey]uint32),
		strings:         map[string]int64{},
		tuples:          map[string]int64{},
		values:          [][]int64{nil},
		sentinels:       map[*ssa.Global]int64{},
		implements:      map[implementsKey]bool{},
	}
	p.labels = make(map[int64]string)
	p.layouts = make(map[types.Type]int64)
	p.traceKinds = make(map[*types.TypeName]traceKind)
	p.traceLayouts = make(map[types.Type]traceLayout)
	p.str("")
	if len(p.historyTypes) > 0 && !p.historyLayout(root) {
		panic(limitation(fmt.Sprintf("%s: history layout does not match the test binary", root.Prog.Fset.Position(root.Pos()))))
	}
	s := &image{modelExecution: p, now: 1}
	if flat {
		s.flat = []int64{}
	} else {
		p.initPages()
	}
	s.alloc(1)
	if a.contexts {
		p.contextRoot = s.alloc(1)
		p.contextTail = s.alloc(1)
	}
	p.holders = p.holders || p.directivesLock()
	// Validate the full call graph before evaluating package initializers
	// or setup, including the comparison peer and full-copy replays.
	if p.compiledBlocks != nil {
		if !p.sharedMemory {
			p.directLimit = p.stepLimit
		}
		for _, fn := range a.functions {
			p.compiledFunction(fn)
		}
	}
	setup := Executor{image: s, t: new(thread), mode: inSetup}
	if a.contexts {
		p.closedDone = setup.channel(0, nil)
		setup.Store(p.closedDone+1, 1)
	}
	if a.panicNil != 0 {
		// panic(nil) creates a zero-sized PanicNilError. The runtime
		// returns the same non-nil pointer on successive panics.
		elem := p.tables[a.panicNil-1].typ.Underlying().(*types.Pointer).Elem()
		addr := setup.allocate(width(elem), elem)
		p.nilPanicValue = -stackBase - p.pack(a.panicNil, addr)
	}
	setup.initGlobals()
	if a.pkgInit != nil {
		setup.push(p.function(a.pkgInit), nil, nil)
		setup.run()
		if s.failure != "" {
			s.raise()
		}
		if len(setup.t.frames) != 0 {
			panic(limitation("package initialization blocked"))
		}
	}
	args := setup.testCaptures(root)
	scenario := s.alloc(1)
	p.runAddr = s.alloc(1)
	setup.Store(scenario, p.runAddr)
	args = append(args, scenario)
	for i, param := range root.Params[1:] {
		if len(p.historyTypes) > 0 && i == 0 {
			setup.historyAddr = setup.allocate(1, types.Typ[types.Int])
			args = append(args, setup.historyAddr)
			continue
		}
		value := setup.input(param.Type(), p.input)
		args = append(args, value)
		if a.invariant != nil {
			p.checks = append(p.checks, p.pack(p.function(a.invariant).id, value))
			pos := a.invariant.Prog.Fset.Position(a.invariant.Pos())
			p.checkSites = append(p.checkSites, fmt.Sprintf("%s:%d", filepath.Base(pos.Filename), pos.Line))
		}
	}
	setup.push(p.function(root), nil, args)
	setup.run()
	if s.failure != "" {
		s.raise()
	}
	if len(s.actors) == 0 {
		panic(misuse("scenario registered no actors"))
	}
	p.fixed, s.objects = slices.Clip(s.objects), nil
	p.distinguishLabels()
	p.retained += bytesOf(p.fixed)
	p.fixedTimers = len(s.timers)
	p.fixedEnd = s.size
	p.typeChecks = setup.findTypeChecks(a.typeInvariants)
	s.initScratch()
	if p.children > 0 {
		s.actors = append(s.actors, make([]thread, p.children)...)
	}
	if a.timed {
		s.actors = append(s.actors, make([]thread, callbackSlots)...)
		if a.dispatchTimers {
			s.actors = append(s.actors, thread{})
		}
		if a.contexts {
			// A deadline has no calling actor to finish propagation.
			s.actors = append(s.actors, thread{})
		}
	}
	if !p.reference {
		p.actorCount = len(s.actors)
	}
	s.expire(0, 0)
	if s.failure != "" {
		s.raise()
	}
	s.checkTypes()
	if err := s.checkError(); err != nil {
		if s.limited {
			panic(limitation("after setup: " + strings.TrimPrefix(s.failure, "model: ")))
		}
		panic("after setup: " + err.Error())
	}
	return s
}

// build wires the selected execution mode into the search machine.
func (run executionConfig) build(root *ssa.Function, mode ModelMode, a analysis, terminal terminalCheck) Machine[ModelState] {
	s := run.initialize(root, mode != ModelOptimized, a)
	if mode == ModelCompare {
		peer := run.initialize(root, false, a)
		peer.freeze()
		s.peer = peer
		if msg := s.difference(peer); msg != "" {
			panic("reference mismatch after setup: " + msg)
		}
	}
	p := s.modelExecution
	m := newModelMachine(len(s.actors))
	m.model = p

	m.Initial = s.freeze()
	m.Unstarted = func(state ModelState, id int) bool {
		p.mu.Lock()
		defer p.mu.Unlock()
		t := &p.view(state).actors[id]
		return len(t.frames) > 0 && !t.started
	}
	m.Offer = func(state ModelState, id int) (string, int) {
		p.mu.Lock()
		defer p.mu.Unlock()
		return p.view(state).offer(id)
	}
	p.fullCopy = func() Machine[ModelState] { return run.build(root, ModelReference, a, terminal) }
	peer := s.peer
	m.StorageBytes = func() int64 {
		p.mu.RLock()
		defer p.mu.RUnlock()
		n := p.retained
		if peer != nil {
			n += peer.retained
		}
		return n
	}
	p.snapshotChanges = p.changes
	p.replayHistory = func(events []Event) []WaitEdge { return p.history(events, m.Resume) }
	m.Changes, m.History = p.snapshotChanges, p.replayHistory
	m.Site = func(state ModelState, id int) string {
		p.mu.Lock()
		defer p.mu.Unlock()
		s := p.view(state)
		return s.stack(&s.actors[id])
	}
	var work workspace
	// resume records the step's accesses for sleep sets when rec is set.
	// Each search brings its own record, so concurrent searches cannot
	// read each other's.
	resume := func(state ModelState, c Choice, rec *stepRecord) ModelState {
		p.mu.Lock()
		defer p.mu.Unlock()
		src := p.view(state)
		if src.flat == nil && !p.uncached {
			// Keep the successor ready for Check and the next step. A
			// failed fork must not leave the old ID pointing at new data.
			dst := &p.views[p.recent^1]
			dst.valid = false
			n := &dst.image
			work.fork(n, src)
			if c.Actor >= 0 {
				work.restore(&n.actors[c.Actor])
			}
			if rec != nil {
				switch {
				case src.contexts || src.children != 0 || c.Actor < 0:
					rec.access = Access{Unknown: true}
				default:
					rec.access = src.parkedAccess(&src.actors[c.Actor])
				}
				n.tracking = &rec.access
				rec.words.reads, rec.words.writes = rec.words.reads[:0], rec.words.writes[:0]
				n.exactWords = &rec.words
			}
			n.stepBase = n.size
			n.advanceWith(c, &work)
			if rec != nil {
				n.tracking, n.exactWords = nil, nil
				// The set is valid until the search's next step.
				w := &rec.words
				slices.Sort(w.reads)
				slices.Sort(w.writes)
				w.reads, w.writes = slices.Compact(w.reads), slices.Compact(w.writes)
				rec.access.exact = w
				if n.failure != "" {
					rec.access = Access{Unknown: true}
				}
			}
			dst.id = n.freeze()
			if rec != nil {
				rec.moved = n.moved
			}
			dst.valid = true
			p.recent ^= 1
			return dst.id
		}
		n := src.fork(c.Actor)
		n.advance(c)
		if n.peer != nil {
			next := n.peer.fork(c.Actor)
			next.advance(c)
			next.freeze()
			n.peer = next
		}
		return n.freeze()
	}
	m.Resume = func(state ModelState, c Choice) ModelState { return resume(state, c, nil) }
	m.Check = func(state ModelState) error {
		p.mu.Lock()
		defer p.mu.Unlock()
		return p.view(state).checkError()
	}
	if len(p.transitions) != 0 {
		m.CheckTransition = p.checkTransition
	}
	for _, label := range p.goals {
		fn := p.predicates[label]
		m.goals = append(m.goals, goal[ModelState]{label, func(state ModelState) bool { return p.holds(state, fn) }})
	}
	for _, r := range p.responses {
		m.Responses = append(m.Responses, Response[ModelState]{r.name, func(s ModelState) bool { return p.holds(s, r.when) }, func(s ModelState) bool { return p.holds(s, r.then) }})
	}
	if p.eventually != 0 {
		m.Eventually = func(state ModelState) bool {
			p.mu.Lock()
			defer p.mu.Unlock()
			return p.view(state).evaluate(p.eventually) != 0
		}
	}
	m.Terminal = func(state ModelState) error {
		p.mu.Lock()
		defer p.mu.Unlock()
		return p.view(state).terminal()
	}
	if a.timed {
		m.Delay = func(state ModelState) time.Duration {
			p.mu.Lock()
			defer p.mu.Unlock()
			return p.view(state).delay()
		}
	}
	if terminal != nil {
		m.Terminal = terminal(m, mode == ModelReference)
	}
	if s.flat == nil && !a.probes && !a.waiters {
		p.reductions(&m)
		built := m
		m.built = &built
		p.bindEntry(&m)
	}
	if s.flat == nil && !p.uncached {
		original := m
		m.recordResume = func(current Machine[ModelState], rec *stepRecord) func(ModelState, Choice) ModelState {
			// Recording would bypass a Resume or Access that the caller
			// replaced, and would miss what a replaced Offer reads.
			if !current.unchanged(&original, inRecord) {
				return nil
			}
			return func(state ModelState, c Choice) ModelState { return resume(state, c, rec) }
		}
	}
	return m
}

// modelMisuse reports a broken API contract without making the error a
// matchable Fault. Native scenarios carry the same distinction in panicFailure.
type modelMisuse string

func (m modelMisuse) Error() string { return string(m) }

// modelPanic keeps the type separate from the text of the fault.
// Existing failures and saved schedules still match through Fault.
type modelPanic struct {
	Fault
	typ string
}

func (p modelPanic) Unwrap() error { return p.Fault }

// checkError returns the failure with the classification saved in the image.
func (s *image) checkError() error {
	if msg := s.mismatch; msg != "" {
		return Violation("reference mismatch: " + msg)
	}
	if msg := s.failure; msg != "" {
		if s.misused {
			return modelMisuse(msg)
		}
		if s.violation {
			return Violation(msg)
		}
		if s.limited {
			return Limitation(msg)
		}
		if s.panicType != "" {
			return modelPanic{Fault(msg), s.panicType}
		}
		return Fault(msg)
	}
	return nil
}

// terminal reports a deadlock if any actor still has a frame when scheduling
// stops. If all of them wait in a directive or for a lock of one that does, the
// program may have no deadlock, since it has no lock there.
func (s *image) terminal() error {
	var caused []bool
	for i := range s.actors {
		if len(s.actors[i].frames) == 0 {
			continue
		}
		if caused == nil {
			caused = s.blockedByDirectives()
		}
		if caused == nil || !caused[i] {
			return Deadlock(i)
		}
	}
	if caused == nil {
		return nil
	}
	for i := range s.actors {
		if t := &s.actors[i]; t.inDirective() {
			held := ""
			if owner := s.holder(t.mutex); owner >= 0 {
				held = fmt.Sprintf(", which actor %d holds", owner)
			}
			return Violation(fmt.Sprintf(directiveWait+"%s: it waits for %s%s", t.site(), s.resource(t.mutex), held))
		}
	}
	return nil
}

// evaluate runs a read-only callback on a saved image. Use a value receiver
// so a fault in the callback cannot change the saved failure field.
func (s image) evaluate(fn int64, args ...int64) int64 {
	v := Executor{image: &s, t: new(thread), mode: inInvariant}
	v.runCallback(fn, args...)
	if s.failure != "" {
		s.raise()
	}
	return v.result
}

// raise passes the failure of an isolated run on to the caller and keeps
// its original classification.
func (s *image) raise() {
	if s.violation {
		panic(contractViolation(s.failure))
	}
	if s.misused {
		panic(misuse(s.failure))
	}
	if s.limited {
		panic(limitation(strings.TrimPrefix(s.failure, "model: ")))
	}
	if s.panicType != "" {
		panic(modelPanic{Fault(s.failure), s.panicType})
	}
	panic(s.failure)
}

// transitionCheck stores the closures and registration site of Transition.
type transitionCheck struct {
	observe, valid int64
	site           string
}

func (p *modelExecution) checkTransition(before ModelState, _ Choice, after ModelState) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, check := range p.transitions {
		a := p.view(before).evaluate(check.observe)
		next := p.view(after)
		b := next.evaluate(check.observe)
		if next.evaluate(check.valid, a, b) == 0 {
			return Violation(check.site)
		}
	}
	return nil
}

// can runs an operation in isolation. An invariant can run before the
// current step has sealed its dirty pages, so copy the visible words
// rather than sharing a page with the probe.
func (s *image) can(fn, held int64) bool {
	if s.scratchWords != nil {
		// The scratch mask belongs to the execution. Keep the caller's
		// writes visible in the probe, then discard the probe's marks.
		defer copy(s.scratchWords, slices.Clone(s.scratchWords))
		dirty := len(s.scratchDirty)
		defer func() { s.scratchDirty = s.scratchDirty[:dirty] }()
	}
	n := s.copyAll()
	n.log, n.tracking, n.tree = nil, nil, memory.Image{}
	if n.flat == nil {
		n.flat = make([]int64, s.size)
		s.readWords(0, n.flat)
	}
	v := Executor{image: n, t: &thread{held: held}, mode: inProbe}
	v.runCallback(fn)
	if n.failure != "" {
		n.raise()
	}
	return len(v.t.frames) == 0 && v.result != 0
}

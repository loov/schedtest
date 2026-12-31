package search

import "time"

// Settings preserves observer and exchange declarations across value
// copies of a handwritten machine. Compiler state stays in the engine.
type Settings[Snapshot comparable] struct {
	// symmetryReason describes the symmetry found when Canonical is set,
	// or why symmetry is unavailable when Canonical is nil.
	SymmetryReason    string
	describesExchange bool // Interchangeable supplied the reason
	Exchange          []ActorRange
	firstEntry        func(Snapshot, int) bool // only the declared registration order
	bound             *boundObservers[Snapshot]
}

func SettingsOf[S comparable](m *Machine[S]) Settings[S]       { return m.bind.Settings }
func ApplySettings[S comparable](m *Machine[S], s Settings[S]) { m.bind.Settings = s }

type Bindings[Snapshot comparable] struct {
	// untested searches skip the symmetry test because the caller
	// compares them with the full search.
	Untested bool
	// isolate keeps callbacks off the goroutine of the caller, see isolated.
	isolate bool
	// Managed frames and ordinary machines leave this nil. Keep the typed
	// search and script bindings out of the copies made by every Explore.
	Execution *executionData[Snapshot]
	Managed   Managed
	Goals     []Goal[Snapshot]
	// reached holds the witnesses of an earlier search with a reduction.
	reached       []Witness
	Native        ReplayFunc
	compiledLanes *laneVerification[Snapshot]
	// built is the compiled machine before the caller could change it.
	Built *Machine[Snapshot]
	Settings[Snapshot]
	LaneWalk[Snapshot]
	StateID     func(Snapshot) uint32
	instance    uint64 // distinguishes machines whose state IDs are local
	WalkFactory func(Machine[Snapshot]) Machine[Snapshot]
	// recordResume returns a Resume that writes each step's accesses to
	// the record, or nil if the caller replaced Resume, Access or Offer in
	// the given machine. Partial order reduction uses it instead of
	// Access for steps the search runs anyway.
	RecordResume func(Machine[Snapshot], *StepRecord) func(Snapshot, Choice) Snapshot
	Entry        func(Machine[Snapshot]) ([]Choice, func(Snapshot) bool)
}

// ModelHooks supplies the proofs and observers of a managed model.
// The search owns the decision to use them after a caller edits the model.
type ModelHooks struct {
	Goals          []Goal[ModelState]
	SymmetryReason string
	Exchange       []ActorRange
	TestSymmetry   func(time.Time) func(ModelState) error
	Entry          func(ModelState) ([]Choice, func(ModelState) bool)
	Record         func(ModelState, Choice, *StepRecord) ModelState
}

// NewManaged associates the model heap before installing callbacks that
// inspect it, including a linear history's terminal check.
func NewManaged(actors int, heap Managed) Machine[ModelState] {
	m := NewModelMachine(actors)
	m.bind.Managed = heap
	return m
}

// BindModel retains one copy of the complete callbacks for all proofs
// and native replay, including models without any reductions.
func BindModel(m *Machine[ModelState], h ModelHooks) {
	b := &m.bind
	b.Goals = h.Goals
	b.SymmetryReason = h.SymmetryReason
	b.Exchange = h.Exchange
	b.TestSymmetry = h.TestSymmetry
	original := *m
	b.Built = &original
	if entry := h.Entry; entry != nil {
		b.Entry = func(current Machine[ModelState]) ([]Choice, func(ModelState) bool) {
			if !Unchanged(&current, &original, InEntry) {
				return nil, nil
			}
			return entry(original.Initial)
		}
	}
	if resume := h.Record; resume != nil {
		b.RecordResume = func(current Machine[ModelState], rec *StepRecord) func(ModelState, Choice) ModelState {
			if !Unchanged(&current, &original, InRecord) {
				return nil
			}
			return func(s ModelState, c Choice) ModelState { return resume(s, c, rec) }
		}
	}
}

// LaneWalk links the path stack, orbit cache and entry checks of one
// traversal. A fork has its own stack and shares the cache.
type LaneWalk[Snapshot comparable] struct {
	// TestSymmetry returns a test of the assumption behind Symmetry for the
	// states of one search. It returns nil if the machine runs the test in
	// Resume or merges nothing.
	TestSymmetry func(deadline time.Time) func(Snapshot) error

	SeenOnResume  func(Snapshot) bool
	StartTogether func() bool
	StartConflict func() bool
	ForkWalk      func(Snapshot) Machine[Snapshot]
	Leave         func(Snapshot)
	Storage       func() (int64, int64, int64)
}

func BindWalk(m *Machine[ModelState], walk LaneWalk[ModelState]) {
	b := &m.bind
	// Snapshots here are path depths. A sibling may reuse the same depth.
	b.StateID = nil
	b.LaneWalk = walk
	storage := walk.Storage
	m.StorageBytes = func() int64 { a, b, c := storage(); return a + b + c }
}

func BindNative(m *Machine[ModelState], replay ReplayFunc) { m.bind.Native = replay }

// TestingBindings lets compiler tests deliberately invalidate individual
// proofs and simulate faulty callbacks on a copy of the machine.
func TestingBindings[S comparable](m *Machine[S]) *Bindings[S] { return &m.bind }

// CheckWalk confirms that a declared walk is active during cross-checks.
func CheckWalk(m Machine[ModelState]) bool {
	return m.bind.WalkFactory == nil || m.bind.WalkFactory(m).bind.SeenOnResume != nil
}

// SkipSymmetryCheck is for cross-checks against the full search.
func SkipSymmetryCheck(m *Machine[ModelState]) { m.bind.Untested = true }

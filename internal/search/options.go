package search

import (
	"fmt"
	"reflect"
	"strings"
	"time"

	"github.com/loov/schedtest/internal/command"
)

// Options controls the search. By default a path may take up to 1000 steps.
// The test fails if the path needs another step.
type Options struct {
	// Stutter permits indefinite waiting when no fair action is enabled.
	Stutter bool
	// OnCover receives the first witness for each Scenario.Cover predicate.
	// It requires at least one.
	OnCover         func(Witness)
	Storage         func(StorageStats)  // called at the end of searches with storage accounting
	Graph           *StateGraph         // optional serial value search graph
	Auto            bool                // let the machine select a search mode
	Reduction       Reduction           // how to prune independent orderings
	Exact           bool                // native: compare encoded snapshots
	Audit           bool                // native: check state keys without pruning; value: check Compact rollback
	Profile         *Profile            // native: count work across runs
	Iterative       bool                // try each bound from zero through PreemptionBound
	TimeLimit       time.Duration       // wall-clock budget between steps or paths
	Seed            int64               // shuffle choices, zero for registration order
	Coverage        bool                // try less frequent actor, label and variant combinations first
	PreemptionBound *int                // maximum switches away from a runnable actor, nil for no limit
	Checkpoint      *Checkpoint         // save or resume a serial value search
	FairActions     []Action            // each continuously enabled action must run
	WeakFair        bool                // require continuously ready actors to run
	Compact         bool                // use the mutation journal
	Rescan          bool                // in Compact mode, ignore Touch and rescan each written array
	ExpectedStates  int                 // initial size of the visited table
	Verify          bool                // compare reductions with exhaustive search
	Workers         int                 // parallel traversals up to GOMAXPROCS, requires concurrency-safe callbacks; serial when MaxRuns is set
	Symmetry        bool                // use Machine.Canonical for visited states
	Schedule        string              // run only these choices; a value machine then ignores search strategy and budgets
	Exhaustive      bool                // disable state merging
	MaxBytes        int64               // limit for what StorageBytes reports, zero for no limit
	MaxRuns         int                 // maximum paths to try, zero for no limit
	MaxSteps        int                 // maximum steps per path, default 1000
	Trace           func(path []Choice) // called after each path
}

// Reduction selects how a value search skips equivalent orderings.
// Options.Symmetry can also be used with DPOR and indexed partial order.
type Reduction uint8

const (
	// ReductionNone leaves order reduction off unless Auto selects it.
	ReductionNone Reduction = iota
	// ReductionPartialOrder uses the machine's declared access sets.
	ReductionPartialOrder
	// ReductionDynamicOrder compares both orders of a pair of steps.
	// Resume must have no side effects outside its return value.
	ReductionDynamicOrder
	// ReductionDPOR backtracks on conflicts. Access must include disabled
	// actors' guard reads, every variant and reads by safety checks. DPOR
	// treats Access.Probe as Unknown, so probed steps always backtrack.
	ReductionDPOR
	// ReductionEntry runs independent actor starts first in a safety
	// search. If an input changes, the search retries without it.
	ReductionEntry
)

const DefaultMaxSteps = 1000

// defaults applies the step limit and replay flag when the caller leaves them
// unset.
func (o *Options) defaults(scheduling command.Scheduling) error {
	if o.MaxSteps == 0 {
		o.MaxSteps = DefaultMaxSteps
	}
	if o.Schedule == "" {
		o.Schedule = flagSchedule()
		if o.Schedule != "" && ReplayFile != nil {
			if err := ReplayFile.CheckScheduling(scheduling); err != nil {
				return fmt.Errorf("schedtest: %w", err)
			}
		}
	}
	return nil
}

// optionUse says where an option applies.
type optionUse uint8

const (
	onNative     optionUse = 1 << iota // the native runner supports it
	onValue                            // value machines support it
	withProgress                       // it can be combined with Eventually and Responses, which need the graph of all states
	onReplay                           // it still applies when a value machine replays one schedule
	onShrink                           // it changes what the native runner reports for one schedule
)

// optionTable has a row for each field of Options, in the same order. The
// searches refuse, keep and save options by this table.
var OptionTable = [...]struct {
	Name string
	use  optionUse
	// saved is the position of the option in the configuration of a
	// checkpoint. Zero means that a resumed search may change it.
	saved int
}{
	{"Stutter", onValue | withProgress | onReplay, 0},
	{"OnCover", onValue | withProgress | onReplay, 0},
	{"Storage", onValue | withProgress | onReplay, 0},
	{"Graph", onValue | onReplay, 0},
	{"Auto", onValue | withProgress, 0},
	{"Reduction", onValue, 0},
	{"Exact", onNative | onShrink, 0},
	{"Audit", onNative | onValue | onShrink, 0},
	{"Profile", onNative, 0},
	{"Iterative", onNative | onValue, 0},
	{"TimeLimit", onNative | onValue, 0},
	{"Seed", onNative | onValue, 2},
	{"Coverage", onNative | onValue, 3},
	{"PreemptionBound", onNative | onValue | onShrink, 5},
	{"Checkpoint", onValue | onReplay, 0},
	{"FairActions", onValue | withProgress | onReplay, 0},
	{"WeakFair", onValue | withProgress | onReplay, 0},
	{"Compact", onValue, 0},
	{"Rescan", onValue, 0},
	{"ExpectedStates", onNative | onValue | withProgress, 0},
	{"Verify", onValue, 0},
	{"Workers", onValue | withProgress, 0},
	{"Symmetry", onValue, 0},
	{"Schedule", onNative | onValue | withProgress | onReplay, 0},
	{"Exhaustive", onNative | onValue, 4},
	{"MaxBytes", onValue, 0},
	{"MaxRuns", onNative | onValue, 0},
	{"MaxSteps", onNative | onValue | withProgress | onReplay | onShrink, 1},
	{"Trace", onNative | onValue | withProgress | onReplay, 0},
}

// only returns the options with the given use and drops the others.
func (o Options) only(use optionUse) Options {
	v := reflect.ValueOf(&o).Elem()
	for i, row := range OptionTable {
		if row.use&use == 0 {
			v.Field(i).SetZero()
		}
	}
	return o
}

// without returns the name of an option that is set and lacks the given use,
// or an empty string.
func (o Options) without(use optionUse) string {
	if o.Workers <= 1 {
		o.Workers = 0 // a serial search
	}
	if len(o.FairActions) == 0 {
		o.FairActions = nil
	}
	v := reflect.ValueOf(&o).Elem()
	for i, row := range OptionTable {
		if row.use&use == 0 && !v.Field(i).IsZero() {
			return row.Name
		}
	}
	return ""
}

// saved formats the options that a resumed search must repeat.
func (o Options) saved() string {
	var parts [len(OptionTable) + 1]string
	v := reflect.ValueOf(&o).Elem()
	for i, row := range OptionTable {
		if row.saved == 0 {
			continue
		}
		f := v.Field(i)
		switch {
		case f.Kind() != reflect.Pointer:
			parts[row.saved] = fmt.Sprint(f, "/")
		case f.IsNil():
			parts[row.saved] = "-1/"
		default:
			parts[row.saved] = fmt.Sprint(f.Elem(), "/")
		}
	}
	return strings.Join(parts[:], "")
}

// forSchedule keeps only the options that apply to a single schedule on a
// value machine, so a test can replay its failure without changing its
// search options. A checkpoint stays for validate to reject, because a
// loop that waits for Checkpoint.Done would never end.
func (o Options) forSchedule() Options {
	if o.Schedule == "" {
		return o
	}
	return o.only(onReplay)
}

// validate rejects option values that no engine accepts. The native search
// calls it before it starts, and Machine.validate calls it and adds the
// constraints of value searches.
func ValidateOptions(o Options) error {
	for _, f := range []struct {
		name     string
		negative bool
	}{
		{"MaxRuns", o.MaxRuns < 0},
		{"MaxSteps", o.MaxSteps < 0},
		{"Workers", o.Workers < 0},
		{"MaxBytes", o.MaxBytes < 0},
		{"ExpectedStates", o.ExpectedStates < 0},
		{"TimeLimit", o.TimeLimit < 0},
		{"PreemptionBound", o.PreemptionBound != nil && *o.PreemptionBound < 0},
		{"Graph.Limit", o.Graph != nil && o.Graph.Limit < 0},
	} {
		if f.negative {
			return fmt.Errorf("schedtest: negative %s", f.name)
		}
	}
	if o.Reduction > ReductionEntry {
		return fmt.Errorf("schedtest: unknown order reduction %d", o.Reduction)
	}
	if o.Iterative && (o.PreemptionBound == nil || o.Checkpoint != nil) {
		return fmt.Errorf("schedtest: iterative search requires a bound and no checkpoint")
	}
	if o.Checkpoint != nil && o.Schedule != "" {
		return fmt.Errorf("schedtest: cannot combine a checkpoint with schedule replay")
	}
	for _, action := range o.FairActions {
		if action == nil {
			return fmt.Errorf("schedtest: nil fair action")
		}
	}
	return CheckPanicNil()
}

// catchPanic and the model both require panic(nil) to produce a
// non-nil value. Probe the runtime since the effective setting includes
// module defaults and can change between compilation and replay.
func CheckPanicNil() (err error) {
	defer func() {
		if recover() == nil {
			err = fmt.Errorf("schedtest: GODEBUG=panicnil=1 is unsupported")
		}
	}()
	panic(nil)
}

package search

import (
	"fmt"
	"reflect"
)

// validate rejects option combinations that Explore cannot run on m.
func Validate[Snapshot comparable](m *Machine[Snapshot], opts Options) error {
	_, err := m.previewMode(opts)
	return err
}

// previewMode prepares the same options as Explore without starting a search.
func (m *Machine[Snapshot]) previewMode(opts Options) (Options, error) {
	opts, _, err := m.prepareSearch(opts)
	if err == nil && opts.Symmetry && opts.Reduction == ReductionPartialOrder && m.untestable() == "" {
		// The combined search prepares a fresh lane walk. A caller
		// can replace a callback and make the walk unavailable.
		err = m.bind.WalkFactory(*m).prepareTogether()
	}
	return opts, err
}

func (m Machine[Snapshot]) prepareTogether() error {
	if m.bind.StartTogether == nil || !m.bind.StartTogether() {
		return fmt.Errorf("schedtest: partial order with symmetry requires cacheable lane steps")
	}
	return nil
}

// prepareSearch checks the caller's options before dropping settings
// ignored by replay. Return the same options we checked for this mode.
func (m *Machine[Snapshot]) prepareSearch(opts Options) (Options, []Choice, error) {
	if err := ValidateOptions(opts); err != nil {
		return opts, nil, err
	}
	if err := opts.Checkpoint.validateID(); err != nil {
		return opts, nil, err
	}
	if name := opts.without(onValue); name != "" {
		return opts, nil, fmt.Errorf("schedtest: %s requires the native runner", name)
	}
	if opts.OnCover != nil && len(m.bind.Goals) == 0 {
		return opts, nil, fmt.Errorf("schedtest: OnCover requires a Cover goal")
	}
	if opts.Storage != nil && m.StorageBytes == nil {
		return opts, nil, fmt.Errorf("schedtest: Storage requires snapshot storage accounting")
	}
	opts = opts.forSchedule()
	route, err := parseSchedule(opts.Schedule)
	if err != nil {
		return opts, nil, err
	}
	return opts, route, m.validateMode(opts)
}

func (m *Machine[Snapshot]) validateMode(opts Options) error {
	if opts.Verify && (opts.MaxRuns > 0 || opts.Exhaustive || opts.Workers > 1) {
		return fmt.Errorf("schedtest: verification requires an unlimited serial value search")
	}
	if opts.Verify && (m.bind.Managed != nil && m.bind.Managed.Reference() || m.bind.Execution.reference()) {
		return fmt.Errorf("schedtest: verification compares merged states, which ModelReference and ModelCompare never have")
	}
	for i, r := range m.Responses {
		if r.Name == "" || r.When == nil || r.Then == nil {
			return fmt.Errorf("schedtest: invalid response %d", i)
		}
		for _, prev := range m.Responses[:i] {
			if prev.Name == r.Name {
				return fmt.Errorf("schedtest: duplicate response %q", r.Name)
			}
		}
	}
	if opts.Stutter && !m.hasProgress() {
		return fmt.Errorf("schedtest: stuttering requires a progress condition")
	}
	if m.hasProgress() {
		if name := opts.without(withProgress); name != "" {
			return fmt.Errorf("schedtest: progress requires the full value graph, without %s", name)
		}
	}

	if opts.Graph != nil && (opts.Iterative || opts.Verify || opts.Checkpoint != nil) {
		return fmt.Errorf("schedtest: graph recording requires a single traversal")
	}
	if len(m.bind.Goals) > 0 && (opts.Iterative || opts.Compact || opts.Symmetry || opts.Workers > 1) {
		return fmt.Errorf("schedtest: Cover requires a serial search without iterative bounds, compaction or symmetry")
	}
	if m.Actors < 0 || m.Offer == nil || m.Resume == nil {
		return fmt.Errorf("schedtest: invalid machine")
	}
	if err := checkValue(reflect.TypeFor[Snapshot]()); err != nil {
		return err
	}
	if m.CheckTransition != nil && (opts.Reduction != ReductionNone || opts.Compact || opts.Symmetry) {
		return fmt.Errorf("schedtest: transition checks require unreduced copied states")
	}
	if opts.Reduction != ReductionNone && (opts.Exhaustive || opts.Compact || opts.policy()) {
		return fmt.Errorf("schedtest: order reduction requires a safety search with state merging and no compact storage or ordering policy")
	}
	switch opts.Reduction {
	case ReductionNone:
	case ReductionPartialOrder:
		if opts.Symmetry {
			if opts.Workers > 1 || opts.Verify || opts.Trace != nil || opts.Graph != nil || opts.budgeted() || opts.MaxRuns != 0 || m.bind.WalkFactory == nil {
				return fmt.Errorf("schedtest: partial order with symmetry requires an unlimited serial lane search")
			}
		} else if m.Access == nil || m.Actors > 64 {
			return fmt.Errorf("schedtest: partial order requires at most 64 actors and access information")
		}
	case ReductionDynamicOrder:
		if m.Actors > 64 || opts.Symmetry {
			return fmt.Errorf("schedtest: dynamic order requires at most 64 actors and no symmetry")
		}
	case ReductionEntry:
		if m.bind.Entry == nil || opts.Workers > 1 || opts.MaxRuns > 0 || opts.budgeted() || opts.Trace != nil || opts.Graph != nil || opts.Symmetry {
			return fmt.Errorf("schedtest: entry reduction requires entry information and an unlimited serial safety search without tracing or symmetry")
		}
	case ReductionDPOR:
		if m.Access == nil || m.Actors > 64 || m.Delay != nil && (m.ClockAccess == nil || m.Actors == 64) || opts.Workers > 1 {
			return fmt.Errorf("schedtest: DPOR requires serial exploration, access sets for all choices and at most 64 actors including the clock")
		}
	}
	if opts.Symmetry && (m.Canonical == nil || opts.Exhaustive) {
		if m.Canonical == nil && m.bind.SymmetryReason != "" {
			return fmt.Errorf("schedtest: symmetry unavailable: %s", m.bind.SymmetryReason)
		}
		return fmt.Errorf("schedtest: symmetry requires a canonical key and state merging")
	}
	if p := m.Mutation; opts.Compact && (opts.Workers > 1 || opts.Exhaustive || p == nil || p.Bind == nil || p.Offer == nil || p.Access == nil || p.Apply == nil && p.ApplyTracked == nil) {
		return fmt.Errorf("schedtest: compact search requires a serial mutation plan with state merging")
	}
	if opts.Audit && !opts.Compact {
		return fmt.Errorf("schedtest: value audit requires compact mode")
	}
	if opts.Rescan && !opts.Compact {
		return fmt.Errorf("schedtest: array rescan requires compact mode")
	}
	if err := m.validateFairness(opts); err != nil {
		return err
	}
	if opts.policy() && (opts.Compact || opts.Symmetry) || opts.budgeted() && (opts.Verify || opts.Workers > 1) {
		return fmt.Errorf("schedtest: budgeted value search requires serial safety exploration without reductions")
	}
	if opts.MaxBytes != 0 && (m.StorageBytes == nil || opts.Compact || opts.Verify || opts.Workers > 1) {
		return fmt.Errorf("schedtest: MaxBytes requires a serial safety machine with storage accounting")
	}
	if opts.Graph != nil && (opts.Workers > 1 || opts.Compact || opts.Reduction == ReductionPartialOrder || opts.Reduction == ReductionDynamicOrder) {
		return fmt.Errorf("schedtest: graph recording requires a serial safety search without speculative steps")
	}
	return nil
}

// checkValue rejects snapshot fields that could share mutable data between
// branches.
func checkValue(t reflect.Type) error {
	path, bad := unsupportedField(t)
	switch {
	case bad == nil:
		return nil
	case path == "":
		return fmt.Errorf("schedtest: unsupported snapshot type %s", bad)
	}
	return fmt.Errorf("schedtest: unsupported snapshot type %s in field %s", bad, path)
}

// unsupportedField returns the first type in t that checkValue rejects and
// its field path.
func unsupportedField(t reflect.Type) (string, reflect.Type) {
	switch t.Kind() {
	case reflect.Bool, reflect.String, reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64, reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return "", nil
	case reflect.Array:
		if path, bad := unsupportedField(t.Elem()); bad != nil {
			return joinField("[]", path), bad
		}
		return "", nil
	case reflect.Struct:
		for i := range t.NumField() {
			f := t.Field(i)
			if path, bad := unsupportedField(f.Type); bad != nil {
				return joinField(f.Name, path), bad
			}
		}
		return "", nil
	}
	return "", t
}

// joinField appends a nested field path, as in Rows[].Pointer.
func joinField(parent, path string) string {
	if path != "" && path[0] != '[' {
		return parent + "." + path
	}
	return parent + path
}

// validateFairness checks the fairness options against the machine. Call
// Options.validate first, which rejects a nil action.
func (m Machine[S]) validateFairness(opts Options) error {
	if (opts.WeakFair || len(opts.FairActions) > 0) && !m.hasProgress() {
		return fmt.Errorf("schedtest: weak fairness requires Eventually or Responses")
	}
	return nil
}

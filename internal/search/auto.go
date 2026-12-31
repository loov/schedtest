package search

import (
	"fmt"
	"reflect"
	"runtime"
)

// Explain describes the engine and optimization selected for these options.
func (m Machine[Snapshot]) Explain(o Options) string {
	if direct := m.directSearch(o); direct != nil {
		return direct.Explain(o)
	}
	if err := o.defaults(m.scheduling()); err != nil {
		return "invalid options: " + err.Error()
	}
	mode := m.selectMode(&o)
	o, err := m.previewMode(o)
	if err != nil {
		return "invalid options: " + err.Error()
	}
	if o.Symmetry && o.Reduction == ReductionDPOR {
		mode += ", symmetry by canonical key only"
	} else if o.Symmetry && m.bind.SymmetryReason != "" && m.Canonical != nil {
		mode += ", " + m.bind.SymmetryReason
	}
	if o.Symmetry && !o.Verify {
		switch why := m.untestable(); {
		case why != "":
			mode += ", not used because " + why
		case m.bind.Managed == nil:
			mode += ", tested on some states after the search"
		default:
			mode += ", tested on some states during the search"
		}
	}
	if o.Workers > 1 {
		if o.MaxRuns > 0 {
			mode += ", serial because MaxRuns limits the paths"
		} else if n := min(o.Workers, runtime.GOMAXPROCS(0)); n > 1 {
			mode += fmt.Sprintf(", %d workers", n)
		} else {
			mode += ", serial because GOMAXPROCS is 1"
		}
	}
	if !o.Auto {
		return mode
	}
	reason := fmt.Sprintf("%s (%d-byte state, %d actors", mode, reflect.TypeFor[Snapshot]().Size(), m.Actors)
	if m.Mutation != nil && m.Mutation.WritePercent > 0 {
		reason += fmt.Sprintf(", %d%% estimated field writes", m.Mutation.WritePercent)
	}
	return reason + ")"
}

// selectMode applies an automatic choice only when the caller left the mode
// open and returns its description.
func (m *Machine[Snapshot]) selectMode(o *Options) string {
	switch {
	case o.Schedule != "":
		return "single schedule"
	case m.hasProgress():
		return "full graph for progress"
	case o.Exhaustive:
		return "exhaustive search"
	case o.Verify:
		return "exhaustive reduction verification"
	case o.policy():
		return "serial search with ordered or resumable choices"
	case o.Reduction == ReductionEntry:
		return "partial order for read-only actor entry"
	case o.Reduction == ReductionDPOR:
		return "dynamic partial order with backtracking"
	case o.Reduction == ReductionDynamicOrder:
		return "dynamic order using successor comparisons"
	case o.Reduction == ReductionPartialOrder:
		return "partial order using declared dependencies"
	case o.Reduction != ReductionNone:
		return "unknown order reduction"
	case o.Compact && o.Symmetry:
		return "compact search with symmetry"
	case o.Compact:
		return "compact search"
	case o.Symmetry:
		return "symmetry reduction"
	case o.Graph != nil:
		return "recorded state graph"
	case len(m.bind.Goals) > 0:
		return "serial search for coverage witnesses"
	case m.CheckTransition != nil:
		return "copied states for transition checks"
	case o.Auto:
		return m.autoMode(o)
	default:
		return "copied states with exact equality"
	}
}

// autoMode chooses between copying, a mutation journal and declared
// dependencies. Small searches need larger states to repay the cost of
// building the journal.
func (m *Machine[Snapshot]) autoMode(o *Options) string {
	size := reflect.TypeFor[Snapshot]().Size()
	var writes int
	if m.Mutation != nil {
		writes = m.Mutation.WritePercent
	}
	threshold := uintptr(512)
	switch {
	case writes >= 75:
		threshold = 4096
	case writes >= 50:
		threshold = 1024
	}
	if m.Actors < 4 {
		threshold *= 8
	}
	// Each candidate must pass the same validation as Explore, so an
	// explicit option such as MaxBytes rules a mode out instead of
	// failing the search.
	if m.Mutation != nil && (o.Audit || size >= threshold) {
		c := *o
		c.Compact = true
		if Validate(m, c) == nil {
			*o = c
			if o.Audit {
				return "compact search for rollback audit"
			}
			return "compact search"
		}
	}
	if m.Access != nil && m.Actors >= 2 && writes < 50 {
		c := *o
		c.Reduction = ReductionPartialOrder
		if Validate(m, c) == nil {
			*o = c
			return "partial order using declared dependencies"
		}
	}
	return "copied states with exact equality"
}

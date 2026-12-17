package schedtest

import (
	"fmt"
	"reflect"
)

// Explain describes the engine and optimization selected for these options.
func (m Machine[Snapshot]) Explain(o Options) string {
	o.defaults()
	mode := m.selectMode(&o)
	if o.Symmetry && m.symmetryReason != "" {
		if m.Canonical == nil {
			return "symmetry unavailable: " + m.symmetryReason
		}
		mode += ", " + m.symmetryReason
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
	case m.Eventually != nil:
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
	case len(m.goals) > 0:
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
	mode := "copied states with exact equality"
	switch {
	case o.Workers <= 1 && m.Mutation != nil && o.Audit:
		o.Compact = true
		return "compact search for rollback audit"
	case o.Workers <= 1 && m.Mutation != nil && size >= threshold:
		o.Compact = true
		mode = "compact search"
	case m.Access != nil && m.Delay == nil && m.Actors >= 2 && m.Actors <= 64 && writes < 50:
		o.Reduction = ReductionPartialOrder
		mode = "partial order using declared dependencies"
	}
	return mode
}

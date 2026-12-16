package schedtest

import (
	"fmt"
	"reflect"
	"time"
)

// Auto selects a compatible value search. Symmetry is opt-in because
// a custom check can distinguish otherwise interchangeable actors.
func Auto(o *Options) { o.Auto = true }

// Timeout is the wall-clock search budget, equivalent to TimeLimit.
func Timeout(d time.Duration) Option { return TimeLimit(d) }

// Explain describes the engine and optimization selected for these options.
func (m Machine[Snapshot]) Explain(o Options) string {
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

func (m *Machine[Snapshot]) selectMode(o *Options) string {
	switch {
	case o.Replay:
		return "native replay"
	case o.Schedule != "" || *replayFlag != "":
		return "single schedule"
	case m.Eventually != nil:
		return "full graph for progress"
	case o.Exhaustive:
		return "exhaustive search"
	case o.Verify:
		return "exhaustive reduction verification"
	case o.policy():
		return "serial search with ordered or resumable choices"
	case o.DPOR:
		return "dynamic partial order with backtracking"
	case o.DynamicOrder:
		return "dynamic order using successor comparisons"
	case o.PartialOrder:
		return "partial order using declared dependencies"
	case o.Compact && o.Symmetry:
		return "compact search with symmetry"
	case o.Compact:
		return "compact search"
	case o.Symmetry:
		return "symmetry reduction"
	case o.Graph != nil:
		return "recorded state graph"
	case o.Auto:
		return m.autoMode(o)
	default:
		return "copied states with exact equality"
	}
}

// BenchmarkSearchModes measures when avoiding a state copy pays for
// interning changed fields. With few actors, short searches spend a
// larger fraction of their time building the journal.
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
		o.PartialOrder = true
		mode = "partial order using declared dependencies"
	}
	return mode
}

func (x *traversal[S]) expired() bool {
	return !x.deadline.IsZero() && !time.Now().Before(x.deadline)
}

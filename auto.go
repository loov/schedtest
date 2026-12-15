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
func (m Machine[S]) Explain(o Options) string { return m.selectMode(&o) }

func (m Machine[S]) selectMode(o *Options) string {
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
	case o.Auto && o.Workers <= 1 && m.Mutation != nil && (o.Audit || reflect.TypeFor[S]().Size() >= 256):
		o.Compact = true
		return fmt.Sprintf("compact search for a reversible %d-byte state", reflect.TypeFor[S]().Size())
	case o.Auto && m.Access != nil && m.Delay == nil && m.Actors <= 64:
		o.PartialOrder = true
		return "partial order using declared dependencies"
	default:
		return "copied states with exact equality"
	}
}

func (x *traversal[S]) expired() bool {
	return !x.deadline.IsZero() && !time.Now().Before(x.deadline)
}

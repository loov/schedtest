package schedtest

import (
	"cmp"
	"math/rand/v2"
	"slices"
	"time"
)

// budgeted reports whether the search uses an ordering policy, a checkpoint or
// a time limit.
func (o Options) budgeted() bool {
	return o.policy() || o.TimeLimit != 0
}

// policy identifies options that require the serial traversal to track choice
// order or preemptions.
func (o Options) policy() bool {
	return o.PreemptionBound != nil || o.Seed != 0 || o.Coverage || o.Checkpoint != nil
}

// deadline returns a zero time for an unlimited search. The caller
// validates the options first.
func (o Options) deadline() time.Time {
	if o.TimeLimit == 0 {
		return time.Time{}
	}
	return time.Now().Add(o.TimeLimit)
}

// spend takes the work in done from the budgets, for another search that has to
// share them. It returns false if nothing is left. MaxBytes needs no change,
// because the machine counts the storage of both searches.
func (o *Options) spend(deadline time.Time, done Stats) bool {
	left := true
	if !deadline.IsZero() {
		o.TimeLimit = time.Until(deadline)
		left = o.TimeLimit > 0
	}
	if o.MaxRuns > 0 {
		o.MaxRuns -= done.Runs
		left = left && o.MaxRuns > 0
	}
	return left
}

// preemptible reports whether switching actors would interrupt a runnable
// actor.
func preemptible(choices []alternative, last int) bool {
	return last >= 0 && slices.ContainsFunc(choices, func(a alternative) bool { return a.choice.Actor == last })
}

// maxSpread limits how many variants of one choice the ordering policy
// sees individually. Wider choices stay one entry, explored in variant
// order, so Choose(name, 1<<30) does not allocate an entry per variant.
const maxSpread = 64

// variants exposes individual outcomes to the ordering policy. Otherwise
// even a shuffled search explores the entire first variant before the next.
func (o Options) variants(choices []alternative) []alternative {
	if o.Seed == 0 && !o.Coverage {
		return choices
	}
	for i, a := range choices {
		if a.count > 1 && a.count <= maxSpread {
			out := slices.Clone(choices[:i])
			for _, b := range choices[i:] {
				if b.count > maxSpread {
					out = append(out, b)
					continue
				}
				for v := range b.count {
					b.choice.Variant = v
					out = append(out, alternative{b.choice, 1})
				}
			}
			return out
		}
	}
	return choices
}

// order shuffles choices by seed and the path key, then gives less visited
// choices priority.
func (o Options) order(choices []alternative, key uint64, hits map[Choice]int) {
	if len(choices) < 2 {
		return
	}
	if o.Seed != 0 {
		rng := rand.New(rand.NewPCG(uint64(o.Seed), key))
		rng.Shuffle(len(choices), func(i, j int) { choices[i], choices[j] = choices[j], choices[i] })
	}
	if o.Coverage {
		slices.SortStableFunc(choices, func(a, b alternative) int { return cmp.Compare(hits[a.choice], hits[b.choice]) })
	}
}

// bounded removes switches beyond the bound and preserves the earlier choice
// order during replay.
func (x *explorer) bounded(choices []alternative, used int, key uint64) []alternative {
	if x.depth != 0 && x.opts.PreemptionBound != nil && used == *x.opts.PreemptionBound {
		last := x.path[x.depth-1].selected().Actor
		if preemptible(choices, last) && len(choices) > 1 {
			x.cut = true
			choices = slices.DeleteFunc(choices, func(a alternative) bool { return a.choice.Actor != last })
		}
	}
	// The original order depends on coverage counts, which may have
	// changed since the first visit. Check the offers before expanding
	// variants so replay can use the saved slice directly.
	if x.opts.Coverage && x.depth < len(x.path) {
		prior := x.path[x.depth].choices
		if sameOffers(choices, prior) {
			return prior
		}
	}
	choices = x.opts.variants(choices)
	x.opts.order(choices, key, x.hits)
	return choices
}

// sameOffers compares Scheduler.choices with a permutation of its expanded
// variants. Each actor occurs once in raw, in increasing order with
// the clock (-1) last. Each expanded choice in prior is unique.
func sameOffers(raw, prior []alternative) bool {
	n := 0
	for _, a := range raw {
		if a.count > maxSpread {
			n++
		} else {
			n += a.count
		}
	}
	if n != len(prior) {
		return false
	}
	for _, a := range prior {
		i, ok := slices.BinarySearchFunc(raw, a.choice.Actor, func(b alternative, id int) int { return cmp.Compare(uint(b.choice.Actor), uint(id)) })
		if !ok {
			return false
		}
		b := raw[i]
		if b.count <= maxSpread {
			if a.choice.Variant >= b.count {
				return false
			}
			b.choice.Variant = a.choice.Variant
			b.count = 1
		}
		if a != b {
			return false
		}
	}
	return true
}

// mixChoice folds one choice into a path key with FNV-1a steps. The key
// identifies the node for the seeded shuffle, so siblings at the same depth
// get independent orders. It must not vary between processes, so
// checkpoints and replays agree. The root key is 0, so actor 0 folds as 1.
// Otherwise it would keep that key and repeat the root's order at every
// depth.
func mixChoice(key uint64, c Choice) uint64 {
	for _, v := range [...]uint64{uint64(c.Actor + 1), uint64(c.Variant), uint64(c.Delay)} {
		key = (key ^ v) * 1099511628211
	}
	return key
}

func (m *Machine[S]) iterative(opts Options) (Stats, error) {
	// Report the storage of the last pass, which holds the most states.
	report := opts.Storage
	var last *StorageStats
	if report != nil {
		opts.Storage = func(s StorageStats) { last = &s }
	}
	st, err := opts.iterate(m.Explore)
	if last != nil {
		report(*last)
	}
	return st, err
}

// iterate raises the preemption limit from zero, sharing the path and time
// budgets across passes. The caller validates o first.
func (o Options) iterate(run func(Options) (Stats, error)) (Stats, error) {
	deadline := o.deadline()
	o.Iterative = false
	if o.Schedule != "" {
		return run(o)
	}
	var total Stats
	maxRuns := o.MaxRuns
	bound := *o.PreemptionBound
	for n := 0; ; n++ {
		if !deadline.IsZero() {
			o.TimeLimit = time.Until(deadline)
			if o.TimeLimit <= 0 {
				break
			}
		}
		if maxRuns > 0 {
			o.MaxRuns = maxRuns - total.Runs
			if o.MaxRuns <= 0 {
				break
			}
		}
		o.PreemptionBound = &n
		stats, err := run(o)
		offsetFailure(err, total.Runs)
		total.Runs += stats.Runs
		total.Steps += stats.Steps
		// An interrupted pass can leave earlier states unvisited.
		total.States = max(total.States, stats.States)
		total.Complete = stats.Complete
		// A complete pass checked every path, so later bounds add nothing.
		total.BoundComplete = stats.Complete || n == bound && stats.BoundComplete
		if err != nil || stats.Complete || n >= bound {
			return total, err
		}
	}
	return total, nil
}

// dominated records the cheapest visit to a state and last actor. A cheaper
// arrival reopens the state because it can afford more switches.
func dominated[K comparable](seen map[K]int, key K, cost int) bool {
	if best, ok := seen[key]; ok && best <= cost {
		return true
	}
	seen[key] = cost
	return false
}

// offsetFailure numbers the failing path after all earlier passes.
func offsetFailure(err error, runs int) {
	if f, ok := err.(*Failure); ok { //nolint:errorlint // Never renumber a nested failure from a different search.
		f.Run += runs
	}
}

package schedtest

import (
	"cmp"
	"fmt"
	"math/rand/v2"
	"slices"
	"time"
)

// MaxPreemptions limits switches away from a still-runnable actor.
// A zero bound permits switches after blocking and completion.
func MaxPreemptions(n int) Option { return func(o *Options) { o.PreemptionBound = &n } }

// TimeLimit sets a wall-clock budget. It cannot interrupt a callback.
func TimeLimit(d time.Duration) Option { return func(o *Options) { o.TimeLimit = d } }

// Seed shuffles enabled actors reproducibly. Zero keeps registration order.
func Seed(n int64) Option { return func(o *Options) { o.Seed = n } }

// Coverage tries the least visited choices first. It counts by actor,
// label and, for machines with source locations, site.
func Coverage(o *Options) { o.Coverage = true }

func (o Options) budgeted() bool {
	return o.policy() || o.TimeLimit != 0
}

func (o Options) policy() bool {
	return o.PreemptionBound != nil || o.Seed != 0 || o.Coverage || o.Checkpoint != nil
}

func (o Options) deadline() (time.Time, error) {
	if o.TimeLimit < 0 || o.PreemptionBound != nil && *o.PreemptionBound < 0 {
		return time.Time{}, fmt.Errorf("schedtest: negative search bound")
	}
	if o.TimeLimit == 0 {
		return time.Time{}, nil
	}
	return time.Now().Add(o.TimeLimit), nil
}

func preemptible(choices []alternative, last int) bool {
	return last >= 0 && slices.ContainsFunc(choices, func(a alternative) bool { return a.choice.Actor == last })
}

func (o Options) order(choices []alternative, depth int, hits map[Choice]int) {
	if o.Seed != 0 {
		rng := rand.New(rand.NewPCG(uint64(o.Seed), uint64(depth)))
		rng.Shuffle(len(choices), func(i, j int) { choices[i], choices[j] = choices[j], choices[i] })
	}
	if o.Coverage {
		slices.SortStableFunc(choices, func(a, b alternative) int { return cmp.Compare(hits[a.choice], hits[b.choice]) })
	}
}

func (x *explorer) bounded(choices []alternative, used int) []alternative {
	if x.depth != 0 && x.opts.PreemptionBound != nil && used == *x.opts.PreemptionBound {
		last := x.path[x.depth-1].selected().Actor
		if preemptible(choices, last) && len(choices) > 1 {
			x.cut = true
			choices = slices.DeleteFunc(choices, func(a alternative) bool { return a.choice.Actor != last })
		}
	}
	// Reuse the order saved on the first visit, even if the coverage
	// counts changed while exploring an earlier sibling.
	if x.opts.Coverage && x.depth < len(x.path) {
		prior := x.path[x.depth].choices
		if len(prior) == len(choices) {
			for _, a := range prior {
				if !slices.Contains(choices, a) {
					return choices
				}
			}
			copy(choices, prior)
		}
	} else {
		x.opts.order(choices, x.depth, x.hits)
	}
	return choices
}

// IterativePreemptions starts with zero preemptions and raises the limit by
// one per pass. It stops at the requested bound or when a pass skips no
// choices. Counts and traces include all passes.
func IterativePreemptions(n int) Option {
	return func(o *Options) { MaxPreemptions(n)(o); o.Iterative = true }
}

func (o Options) iterate(run func(Options) (Stats, error)) (Stats, error) {
	if o.PreemptionBound == nil || o.Checkpoint != nil {
		return Stats{}, fmt.Errorf("schedtest: iterative search requires a bound and no checkpoint")
	}
	deadline, err := o.deadline()
	if err != nil {
		return Stats{}, err
	}
	o.Iterative = false
	if o.Schedule != "" || *replayFlag != "" {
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
		MaxPreemptions(n)(&o)
		stats, err := run(o)
		total.Runs += stats.Runs
		total.Steps += stats.Steps
		total.States += stats.States
		total.Complete = stats.Complete
		if err != nil || stats.Complete || n >= bound {
			return total, err
		}
	}
	return total, nil
}

// For the same world and last actor, a visit with fewer switches has
// every continuation available to a costlier visit. Reopen cheaper paths.
func dominated[K comparable](seen map[K]int, key K, cost int) bool {
	if best, ok := seen[key]; ok && best <= cost {
		return true
	}
	seen[key] = cost
	return false
}

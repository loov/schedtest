package schedtest

import "fmt"

// forSchedule keeps only the options that apply to a single schedule on a
// value machine, so a test can replay its failure without changing its
// search options. A checkpoint stays for validate to reject, because a
// loop that waits for Checkpoint.Done would never end.
func (o Options) forSchedule() Options {
	if o.Schedule == "" {
		return o
	}
	return Options{
		Schedule:    o.Schedule,
		MaxSteps:    o.MaxSteps,
		Stutter:     o.Stutter,
		WeakFair:    o.WeakFair,
		FairActions: o.FairActions,
		Checkpoint:  o.Checkpoint,
		Graph:       o.Graph,
		OnCover:     o.OnCover,
		Storage:     o.Storage,
		Trace:       o.Trace,
	}
}

// validate rejects option values that no engine accepts. The native search
// calls it before it starts, and Machine.validate calls it and adds the
// constraints of value searches.
func (o Options) validate() error {
	for _, f := range []struct {
		name     string
		negative bool
	}{
		{"MaxRuns", o.MaxRuns < 0},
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
	return nil
}

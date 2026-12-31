package schedtest

import "cmp"

// A search can reject the plan, invalidate a symmetry assumption, or
// find a failing path. Only the last case needs a diagnostic replay.
type searchIssue struct {
	cause     error
	asymmetry *asymmetry
	planError bool
	exited    bool
	limited   bool
}

// Even after sound, inspecting an error can call a user method that
// exits its goroutine. Keep classification with the callbacks.
func (m *Machine[S]) classify(err error, symmetry bool, callback callbackKind) searchIssue {
	if err == nil {
		return searchIssue{}
	}
	issue := searchIssue{cause: err}
	if exit := m.isolated(func() {
		if symmetry {
			issue.asymmetry, _ = find[*asymmetry](err)
			if issue.asymmetry != nil {
				return
			}
		}
		if planIssue(err) {
			issue.planError = true
			return
		}
		if p, ok := find[*panicFailure](err); ok {
			if callback != noCallback {
				p.callback = callback
			}
			issue.exited = p.exited
		}
		issue.limited = has[pathLimit](err)
	}); exit != nil {
		issue.cause, issue.exited = exit, true
	}
	return issue
}

// failure replays the path on the original machine, without the
// traversal's reduction checks and coverage callbacks.
func (x *traversal[S]) failure(original *Machine[S], opts Options, route []Choice, issue searchIssue) (Stats, error) {
	err := issue.cause
	// A merge can reach Trace before the search polls every actor
	// and the clock. Give a failure on the path precedence over Trace.
	trace := x.callback == traceCallback
	// Calling an exiting callback again would end the caller's goroutine.
	if issue.exited {
		x.stats.Complete, x.stats.BoundComplete = false, false
	}
	// An exit from here on must not hide err.
	var exit error
	if route == nil && (x.callback == noCallback || trace) {
		// Workers check safety before Eventually, a response search
		// does not repeat a condition in a merged state, and a goal is
		// not asked again once it holds. At the step limit, a plain
		// search does not ask the actors after the first ready one.
		// The path shows none of this, so report what its replay
		// finds first.
		mustReplay := trace || issue.limited || opts.Workers > 1 && x.machine.Eventually != nil ||
			len(x.machine.Responses) > 0 || len(x.machine.goals) > 0
		if !issue.exited && mustReplay {
			r := original.newReplay(opts)
			exit = original.isolated(func() {
				first := r.run(x.path)
				// A path of a wrong Mutation may not replay at all.
				if modelFailure(first) || has[*panicFailure](first) || has[pathLimit](first) {
					err, x.path = first, r.path
				}
			})
		}
		if !trace && !x.counted {
			exit = cmp.Or(exit, original.isolated(func() { x.finishLast() })) // err came first
		}
	}
	if x.path == nil {
		x.path = []Choice{}
	}
	f := &Failure{Run: x.stats.Runs, Cause: err, Path: x.path, requested: route,
		stutter: opts.Stutter, weakFair: opts.WeakFair, customFair: len(opts.FairActions) > 0}
	if len(route) > opts.MaxSteps {
		f.requestLimit = opts.MaxSteps
	}
	if opts.Graph != nil {
		opts.Graph.highlight(x.path)
		g := *opts.Graph
		f.Graph = &g
	}
	if !issue.exited {
		exit = cmp.Or(original.isolated(func() { original.diagnose(f, opts, route == nil || minimizing()) }), exit)
		if exit != nil {
			f.incomplete(exit)
		}
	}
	return x.stats, f
}

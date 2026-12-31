package search

import (
	"cmp"
)

// A search can reject the plan, invalidate a symmetry assumption, or
// find a failing path. Only the last case needs a diagnostic replay.
type searchIssue struct {
	cause     error
	asymmetry *Asymmetry
	planError bool
	exited    bool
	limited   bool
}

// SearchLimit looks through the wrappers that a search puts around a
// step limit. A panic can wrap a PathLimit of its own.
func SearchLimit(err error) (PathLimit, bool) {
	if f, ok := err.(*Failure); ok { //nolint:errorlint // Only inspect search wrappers.
		err = f.Cause
	}
	if r, ok := err.(*responseFailure); ok { //nolint:errorlint // A pending response has its own search.
		err = r.cause
	}
	limit, ok := err.(PathLimit) //nolint:errorlint // Do not unwrap a panic payload.
	return limit, ok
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
			issue.asymmetry, _ = Find[*Asymmetry](err)
			if issue.asymmetry != nil {
				return
			}
		}
		if PlanIssue(err) {
			issue.planError = true
			return
		}
		if p, ok := Find[*PanicFailure](err); ok {
			if callback != NoCallback {
				p.callback = callback
			}
			issue.exited = p.exited
		}
		_, issue.limited = SearchLimit(err)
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
	trace := x.callback == TraceCallback
	// Calling an exiting callback again would end the caller's goroutine.
	if issue.exited {
		x.stats.Complete, x.stats.BoundComplete = false, false
	}
	// An exit from here on must not hide err.
	var exit error
	if route == nil && (x.callback == NoCallback || trace) {
		// Workers check safety before Eventually, a response search
		// does not repeat a condition in a merged state, and a goal is
		// not asked again once it holds. At the step limit, a plain
		// search does not ask the actors after the first ready one.
		// The path shows none of this, so report what its replay
		// finds first.
		mustReplay := trace || issue.limited || opts.Workers > 1 && x.machine.Eventually != nil ||
			len(x.machine.Responses) > 0 || len(x.machine.bind.Goals) > 0
		if !issue.exited && mustReplay {
			r := NewReplay(*original, opts)
			exit = original.isolated(func() {
				first := r.Run(x.path)
				// A path of a wrong Mutation may not replay at all.
				if _, limit := SearchLimit(first); limit || ModelFailure(first) || Has[*PanicFailure](first) {
					err, x.path, x.progressPanic = first, r.Path, r.progressPanic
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
		progressPanic: x.progressPanic, stutter: opts.Stutter, weakFair: opts.WeakFair, customFair: len(opts.FairActions) > 0}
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

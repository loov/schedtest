package search

import (
	"errors"
	"fmt"
	"path/filepath"
	"runtime"

	"github.com/loov/schedtest/internal/command"
)

// Profile counts work during native searches, including probes after
// Nudge. Bytes counts snapshot bytes before hashing, excluding the contents
// of nested frames and fragments. Use a new Profile for each search.
type Profile struct {
	Setups    int // runs started, each restarting the test from the beginning
	Replayed  int // steps re-executed to reach the start of a new branch
	Checks    int // calls to the Scheduler.Check invariant
	Snapshots int // states encoded for the visited table or audit
	Bytes     int // total encoded snapshot bytes
}

// Alternative groups the variants of one ready actor or clock advance.
type Alternative struct {
	Choice Choice
	Count  int
}

// A CrossRunError depends on a previous run that replay would skip.
type CrossRunError struct{ Cause error }

func (e CrossRunError) Error() string { return e.Cause.Error() }

func PrepareNative(opts *Options) error {
	if err := opts.defaults(command.Native); err != nil {
		return err
	}
	if err := ValidateOptions(*opts); err != nil {
		return err
	}
	if name := opts.without(onNative); name != "" {
		return fmt.Errorf("schedtest: %s requires a value machine", name)
	}

	return nil
}

func ReplayNativeOptions(o Options) Options { return o.only(onShrink) }

func MarkTrace(err error) {
	if p, ok := Find[*PanicFailure](err); ok {
		p.callback = TraceCallback
	}
}
func MinimizeNative(f *Failure, retry func([]Choice) *Failure) { f.minimize(retry) }

func NewNativeFailure(run int, err error, path, route []Choice, sites []SourceSite, needsStop bool, opts Options) *Failure {
	f := &Failure{native: true, needsStop: needsStop, Run: run, Cause: err, Path: path, requested: route, nativeAudit: opts.Audit}
	if len(route) > opts.MaxSteps {
		f.requestLimit = opts.MaxSteps
	}
	if opts.PreemptionBound != nil {
		f.nativeBound = new(*opts.PreemptionBound)
	}
	for i, c := range path {
		var site SourceSite
		if i < len(sites) {
			site = sites[i]
		}
		f.Events = append(f.Events, Event{Step: i + 1, Choice: c, Site: site.String()})
	}

	f.formatDetails()
	return f
}

var ErrLostWakeup = errors.New("lost wakeup: a nudge changed the state")

// SourceSite holds the actor name and return address until a failure needs a
// source location.
type SourceSite struct {
	Name string
	PC   uintptr
}

// String resolves the actor's return address to a file and line when
// available.
func (site SourceSite) String() string {
	if site.PC == 0 {
		return site.Name
	}
	frame, _ := runtime.CallersFrames([]uintptr{site.PC}).Next()
	return fmt.Sprintf("%s ./%s:%d", site.Name, filepath.Base(frame.File), frame.Line)
}

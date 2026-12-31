package search

import (
	"flag"
	"fmt"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/loov/schedtest/internal/command"
	"github.com/loov/schedtest/internal/statekey"
)

// Preserve flag.Getter and the effective schedule shown by flag.Lookup,
// including when the last assignment came from a replay file.
type scheduleValue string

func (v *scheduleValue) String() string { return string(*v) }
func (v *scheduleValue) Get() any       { return string(*v) }
func (v *scheduleValue) Set(s string) error {
	*v, ReplayFile = scheduleValue(s), nil
	return nil
}

var ReplayFlag = new(string)

var ReplayFile *command.Record

func init() {
	flag.Var((*scheduleValue)(ReplayFlag), "schedtest.replay", "run one schedule, e.g. 0,1.2,@1s")
	flag.Func("schedtest.replay-file", "read a schedule from a saved failure", func(path string) error {
		record, err := command.Load(path)
		if err != nil {
			return err
		}
		if record.Schedule == "" {
			return fmt.Errorf("no schedule in %s", path)
		}
		*ReplayFlag, ReplayFile = record.Schedule, &record
		return nil
	})
}

// flagSchedule returns the schedule of the replay flag. Read the flag only
// here, because it does not apply while an input is minimized.
func flagSchedule() string {
	if *ReplayFlag != "" && command.Fresh() {
		return ""
	}
	return *ReplayFlag
}

// Schedule encodes a path for Options.Schedule or -schedtest.replay.
// A non-nil empty path encodes as "[]" to replay zero steps. A nil
// path leaves the schedule unspecified.
func Schedule(path []Choice) string {
	if path != nil && len(path) == 0 {
		return "[]"
	}
	fields := make([]string, len(path))
	for j, c := range path {
		fields[j] = strconv.Itoa(c.Actor)
		if c.Actor < 0 {
			fields[j] = "@" + c.Delay.String()
		} else if c.Variant != 0 {
			fields[j] += "." + strconv.Itoa(c.Variant)
		}
	}
	return strings.Join(fields, ",")
}

// parseSchedule decodes actor, variant and clock tokens. An empty string
// requests a fresh search.
func parseSchedule(raw string) ([]Choice, error) {
	if raw == "" {
		return nil, nil
	}
	if raw == "[]" {
		return []Choice{}, nil
	}
	var path []Choice
	for field := range strings.SplitSeq(raw, ",") {
		if s, ok := strings.CutPrefix(field, "@"); ok {
			if d, err := time.ParseDuration(s); err == nil && d > 0 {
				path = append(path, Choice{Actor: -1, Delay: d})
				continue
			}
		} else {
			a, v, ok := strings.Cut(field, ".")
			if !ok {
				v = "0"
			}
			id, e := strconv.Atoi(a)
			n, err := strconv.Atoi(v)
			if e == nil && err == nil && id >= 0 && n >= 0 {
				path = append(path, Choice{Actor: id, Variant: n})
				continue
			}
		}
		return nil, fmt.Errorf("schedtest: invalid schedule item %q", field)
	}
	return path, nil
}

// unavailable identifies the first requested step the runner could not
// execute. A Failure already names schedtest, so callers that return it
// directly add the prefix.
func unavailable(j int, c Choice) error {
	return fmt.Errorf("schedule step %d unavailable: %s", j+1, Schedule([]Choice{c}))
}

// Failure records a path ending in a violation, panic or search error.
// Path is the original trace. Shorter, when present, reproduces the error.
// If a method of the error panics even on its own type, or the error wraps
// itself, Cause holds a stand-in that formats like it and that errors.Is and
// errors.As can still search.
type Failure struct {
	script        *scriptFailure
	Graph         *StateGraph
	needsStop     bool
	Events        []Event
	Waits         []string
	WaitFor       []WaitEdge
	requested     []Choice
	requestLimit  int // polls at this step can fail before the next requested choice
	Run           int
	Cause         error
	reducedCause  error
	Path, Shorter []Choice
	Details       string
	warnings      string
	stackSites    bool // the model puts the location before the stack and source text
	// These options decide whether a path fails its progress conditions.
	stutter, weakFair, customFair bool
	native                        bool // replay with goroutines
	nativeBound                   *int
	nativeAudit                   bool
}

// Unwrap exposes the cause for errors.Is and errors.As.
func (f *Failure) Unwrap() error { return f.Cause }

// Reproducer returns the reduced schedule if available, then the requested
// replay schedule, otherwise the original path. It returns nil when a
// failure requires several runs or a reduction callback, or when a callback
// ended the goroutine of a worker, which would end the test in a replay.
// Treat the slice as read-only.
func (f *Failure) Reproducer() []Choice {
	if Has[crossRunError](f.Cause) {
		return nil
	}
	if p, ok := Find[*PanicFailure](f.Cause); ok && (p.exited || p.callback == reductionCallback) {
		return nil
	}
	if f.Shorter != nil {
		return f.Shorter
	}
	if f.requested != nil {
		return f.requested
	}
	return f.Path
}

// ran returns the steps that led to the failure: the reduced schedule if
// available, otherwise the original path. A requested replay can hold more
// steps than ran, so reports that describe the failure use this and only
// instructions to repeat it use Reproducer.
func Ran(f *Failure) []Choice {
	if f.Shorter != nil {
		return f.Shorter
	}
	return f.Path
}

// reportCause keeps wrapped detail such as a history with the path that
// produced it. Matches deliberately ignores that detail.
func ReportCause(f *Failure) error {
	if f.reducedCause != nil {
		return f.reducedCause
	}
	return f.Cause
}

// Error shows the failing path, any reduction and the flag that replays it.
func (f *Failure) Error() string {
	var b strings.Builder
	fmt.Fprintf(&b, "schedtest: path %d: ", f.Run)
	if f.script != nil {
		fmt.Fprintf(&b, "%s: ", f.script.context)
	}
	fmt.Fprintf(&b, "%v\nsteps: ", ReportCause(f))
	for i, c := range Ran(f) {
		if i != 0 {
			b.WriteString(", ")
		}
		b.WriteString(c.String())
	}
	path := f.Reproducer()
	if f.Shorter != nil {
		if len(path) < len(f.Path) {
			fmt.Fprintf(&b, "\nreduced from %d to %d steps", len(f.Path), len(path))
		}
		if before, after := switches(f.Path), switches(path); after < before {
			fmt.Fprintf(&b, "\nreduced from %d to %d actor switches", before, after)
		}
	}
	b.WriteString(f.Details)
	if flag := replayFlagText(path); flag != "" {
		b.WriteString("\nreplay: " + flag)
	}
	return b.String()
}

// replayFlagText formats the flag that replays path, quoting the empty
// schedule so shells do not expand it. It returns "" for a nil path.
func replayFlagText(path []Choice) string {
	switch {
	case path == nil:
		return ""
	case len(path) == 0:
		return "-schedtest.replay='[]'"
	}
	return "-schedtest.replay=" + Schedule(path)
}

// recording returns m with callbacks that add the steps and the blocked
// actors of a replay to f.
func (m Machine[Snapshot]) recording(f *Failure) Machine[Snapshot] {
	resume := m.Resume
	p := m.bind.Managed
	logged := p != nil && p.Logged(m.Changes, m.History)
	m.Resume = func(s Snapshot, c Choice) Snapshot {
		where := "clock"
		if c.Actor >= 0 {
			where = m.Site(s, c.Actor)
		}
		f.Events = append(f.Events, Event{Step: len(f.Events) + 1, Choice: c, Site: where})
		next := resume(s, c)
		if logged {
			return next
		}
		event := &f.Events[len(f.Events)-1]
		if m.Changes != nil {
			event.Changes = m.Changes(s, next)
		} else {
			changes(event, "", reflect.ValueOf(s), reflect.ValueOf(next))
		}
		return next
	}
	// A path that stops early, such as a progress witness, has no blocked
	// actors to report.
	if terminal := m.Terminal; terminal != nil {
		m.Terminal = func(s Snapshot) error {
			for i := range m.Actors {
				if label, _ := m.Offer(s, i); label != "" {
					f.Waits = append(f.Waits, fmt.Sprintf("actor %d → %s (%s)", i, label, m.Site(s, i)))
				}
			}
			return terminal(s)
		}
	}
	return m
}

// changes walks unequal snapshot fields to record changes at a single step.
func changes(b *Event, name string, a, z reflect.Value) {
	if !a.Equal(z) {
		changedFields(b, name, a, z)
	}
}

// changedFields descends only into children whose paths we must print.
func changedFields(b *Event, name string, a, z reflect.Value) {
	switch a.Kind() {
	case reflect.Struct:
		for i := range a.NumField() {
			x, y := a.Field(i), z.Field(i)
			if x.Equal(y) {
				continue
			}
			field := a.Type().Field(i).Name
			if name != "" {
				field = name + "." + field
			}
			changedFields(b, field, x, y)
		}
	case reflect.Array:
		for i := range a.Len() {
			if x, y := a.Index(i), z.Index(i); !x.Equal(y) {
				changedFields(b, fmt.Sprintf("%s[%d]", name, i), x, y)
			}
		}
	default:
		if name == "" {
			name = "state"
		}
		b.Changes = append(b.Changes, Change{Field: name, Before: fieldText(a), After: fieldText(z)})
	}
}

// The report compares these strings across steps. A String method can
// give several values the same label, so format the scalar itself.
func fieldText(v reflect.Value) string {
	switch v.Kind() {
	case reflect.Bool:
		return strconv.FormatBool(v.Bool())
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return strconv.FormatInt(v.Int(), 10)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return strconv.FormatUint(v.Uint(), 10)
	case reflect.Float32, reflect.Float64:
		return strconv.FormatFloat(v.Float(), 'g', -1, v.Type().Bits())
	case reflect.Complex64, reflect.Complex128:
		return strconv.FormatComplex(v.Complex(), 'g', -1, v.Type().Bits())
	case reflect.String:
		return v.String()
	case reflect.Interface:
		if !v.IsNil() {
			x := v.Elem()
			return fmt.Sprintf("%s(%s)", x.Type(), fieldText(x))
		}
	}
	return fmt.Sprint(v)
}

// minimize minimizes the failing path within a fixed retry budget. A shorter
// path must reproduce the same failure.
func (f *Failure) minimize(retry func([]Choice) *Failure) {
	// A shortened prefix can leave a native operation blocked forever
	// even when the complete failing schedule unblocked every actor.
	if f.needsStop || f.requested != nil && !minimizing() {
		return
	}
	// Deleting steps can break the cycle of a progress witness.
	if !ModelFailure(f.Cause) || Has[ProgressError](f.Cause) {
		return
	}
	path := f.Path
	accept := func(candidate []Choice) bool {
		other := retry(candidate)
		if other == nil || !f.Matches(other) {
			return false
		}
		if len(other.Path) > len(path) || (len(other.Path) == len(path) && switches(other.Path) >= switches(path)) {
			return false
		}
		path = other.Path
		f.Shorter = path
		f.reducedCause = Sound(other.Cause)
		f.Events, f.Details, f.warnings = other.Events, other.Details, other.warnings
		f.stackSites = other.stackSites
		f.Waits, f.WaitFor = other.Waits, other.WaitFor
		return true
	}
	budget := 192
	// Drop the steps of a requested schedule that lie after the failure.
	if len(path) < len(f.requested) {
		budget--
		if other := retry(path); other != nil && f.Matches(other) && len(other.Path) == len(path) {
			f.Shorter = path
		}
	}
	for size := len(path) / 2; size > 0 && budget > 0; size /= 2 {
		for j := 0; j+size <= len(path) && budget > 0; {
			budget--
			if !accept(slices.Delete(slices.Clone(path), j, j+size)) {
				j += size
			}
		}
	}
	// Join runs of the same actor without changing its local order.
	// Replay rejects moves across a necessary dependency.
	budget += 64
	next := make([]int, len(path))
	last := make(map[int]int)
	for i := 1; i < len(path) && budget > 0; {
		if i == 1 {
			// Index each new path once. Searching the suffix at every
			// switch was quadratic when no actor ran twice.
			clear(last)
			clock := len(path)
			for k := len(path) - 1; k >= 0; k-- {
				id := path[k].Actor
				if id < 0 {
					clock = k
				}
				j := last[id]
				if j >= clock {
					j = 0
				}
				next[k], last[id] = j, k
			}
		}
		j := next[i-1]
		if j <= i {
			i++
			continue
		}
		k := j + 1
		for k < len(path) && path[k].Actor == path[j].Actor {
			k++
		}
		candidate := slices.Clone(path)
		copy(candidate[i:], path[j:k])
		copy(candidate[i+k-j:k], path[i:j])
		budget--
		if accept(candidate) {
			i = 1
		} else {
			i++
		}
	}
}

// modelFailure reports whether err comes from the code under test: a
// violation, deadlock, fault, panic, lost wakeup or unmet progress
// condition. Invalid options, misuse and exceeded step limits do not.
func ModelFailure(err error) bool {
	if p, ok := Find[*PanicFailure](err); ok {
		return !p.misuse && p.callback == NoCallback
	}
	return Has[Violation](err) || Has[Deadlock](err) || Has[Fault](err) ||
		Has[ProgressError](err) || Wraps(err, errLostWakeup)
}

// FailureSignature identifies an error across replays and smaller inputs.
// A violation or fault is its own text without wrapped detail, such as a
// linearizability history, and a deadlock ignores which actor blocked
// because removing an actor renumbers the rest. A progress failure keeps
// its response name and whether the path stops or cycles, since a smaller input moves the
// cycle. A panic drops its stack and keeps the rest of its text even if the
// panic value is one of the errors above, as saved failure files expect. It
// does not hold the type of the panic value, see samePanicType.
func FailureSignature(err error) string {
	err = Sound(err)
	if Has[*PanicFailure](err) {
		return signatureType(err) + " " + withoutStack(err)
	}
	// These names are part of saved replay records. %T would use the
	// implementation package instead of the public name.
	if v, ok := Find[Violation](err); ok {
		return "schedtest.Violation " + string(v)
	}
	if f, ok := Find[Fault](err); ok {
		return "schedtest.Fault " + string(f)
	}
	if Has[Deadlock](err) {
		return "schedtest.Deadlock"
	}
	if p, ok := Find[ProgressError](err); ok {
		if q, ok := Find[*responseFailure](err); ok {
			return fmt.Sprintf("schedtest.ProgressError response=%q cycle=%v", q.name, p.CycleStart >= 0)
		}
		return fmt.Sprintf("schedtest.ProgressError cycle=%v", p.CycleStart >= 0)
	}
	return signatureType(err) + " " + err.Error()
}

// samePanic reports whether two errors come from equal panics. The native
// runner adds the actor to a panic, which gives it another signature.
func samePanic(a, b error) bool {
	p, ok := Find[*PanicFailure](a)
	q, both := Find[*PanicFailure](b)
	if !ok || !both || p.incomplete || q.incomplete || p.Message != q.Message || reflect.TypeOf(p.Raw) != reflect.TypeOf(q.Raw) {
		return false
	}
	// A diagnostic replay runs the actor body in a Resume callback.
	// An assertion or a panic during cleanup still needs its own origin.
	return p.Origin == q.Origin ||
		p.Origin == ActorPanic && q.Origin == CallbackPanic ||
		p.Origin == CallbackPanic && q.Origin == ActorPanic
}

// Both Failure.Matches and saved schedules need the origin as well as
// the payload type. Actor.Fatal and panic(Violation(...)) can have the
// same text and payload.
type nativePanicKey struct {
	origin PanicOrigin
	typ    reflect.Type
}

func (p *PanicFailure) key() (nativePanicKey, bool) {
	return nativePanicKey{p.Origin, reflect.TypeOf(p.Raw)}, !p.incomplete
}

// samePanicType reports whether two panics have values of one type, which
// tells panic(1) from panic("1"). It is true if neither error is a panic.
func SamePanicType(a, b error) bool {
	p, ok := Find[*PanicFailure](a)
	q, both := Find[*PanicFailure](b)
	if ok || both {
		if !ok || !both {
			return false
		}
		x, left := p.key()
		y, right := q.key()
		return left && right && x == y
	}
	x, left := Find[ModelPanic](a)
	y, right := Find[ModelPanic](b)
	return left == right && x.Type == y.Type
}

// withoutStack formats err without the stack of a panic.
func withoutStack(err error) string {
	if p, ok := Find[*PanicFailure](err); ok {
		return strings.TrimSuffix(err.Error(), "\n"+p.stack)
	}
	return fmt.Sprint(err)
}

// searchFailure excludes failures wrapped as evidence in a verification
// diagnostic. Those paths may never fail on replay.
func SearchFailure(err error) (*Failure, bool) {
	if Has[*verificationError](err) {
		return nil, false
	}
	return Find[*Failure](err)
}

// Matches reports whether err is a Failure with the same violation,
// fault, panic, lost wakeup or progress failure as f, or another deadlock.
// Two panics match if their values have the same type, origin and
// complete text. A placeholder for a cyclic or oversized value never matches.
// If formatting panics, the type alone identifies a zero-sized value.
// Detail wrapped around a violation, such as a linearizability history,
// is ignored so a smaller input can match. Errors from verification, invalid
// options, a Trace callback, misuse of the schedtest API or step limits
// never match. Unlocking an unlocked Mutex, or calling Cond.Wait without
// it, fails like sync does and matches as a failure of the code under test.
func (f *Failure) Matches(err error) bool {
	other, ok := SearchFailure(err)
	return ok && ModelFailure(other.Cause) && ModelFailure(f.Cause) &&
		FailureSignature(f.Cause) == FailureSignature(other.Cause) && SamePanicType(f.Cause, other.Cause)
}

// switches counts changes of actor across the path, ignoring clock advances.
func switches(path []Choice) int {
	count, last := 0, -1
	for _, c := range path {
		if c.Actor < 0 {
			continue
		}
		if last >= 0 && c.Actor != last {
			count++
		}
		last = c.Actor
	}
	return count
}

// runScenario runs native paths and retries shorter schedules when a failure
// can be reproduced safely.
func RunScenario(t *testing.T, setup func(*Scheduler), o Options) (Stats, error) {
	stats, err := SearchPaths(t, setup, o)
	if f, ok := Find[*Failure](err); ok {
		f.minimize(func(path []Choice) *Failure {
			if len(path) == 0 {
				return nil
			}
			// Keep options that change what a replay reports. Callbacks,
			// budgets and search strategy do not apply to one schedule.
			retry := o.only(onShrink)
			retry.Schedule = Schedule(path)
			_, err := SearchPaths(t, setup, retry)
			failed, _ := Find[*Failure](err)
			return failed
		})
	}
	return stats, err
}

// diagnose replays failures on machines with source information to collect
// events and waits. It leaves ordinary callbacks single-shot.
func (m Machine[Snapshot]) diagnose(f *Failure, o Options, shrink bool) {
	if shrink && (m.Site != nil || minimizing()) {
		f.minimize(func(candidate []Choice) *Failure {
			r := NewReplay(m, o)
			return &Failure{Cause: r.Run(candidate), Path: r.Path}
		})
	}
	if m.Site == nil {
		return
	}
	f.stackSites = m.bind.Managed != nil
	f.Events, f.Waits, f.WaitFor = nil, nil, nil
	err := NewReplay(m.recording(f), o).Run(Ran(f))
	var diverged error
	if history := m.replayHistory(); history != nil {
		func() {
			// A broken replay must not replace the failure it explains.
			defer CatchPanic(&diverged)
			f.WaitFor = history(f.Events)
		}()
		for _, edge := range f.WaitFor {
			f.Waits = append(f.Waits, edge.String())
		}
	}
	f.warnings = ""
	if diverged != nil {
		f.warnings += fmt.Sprintf("\n  no wait graph: %s", withoutStack(diverged))
	}
	if ModelFailure(f.Cause) && !f.Matches(&Failure{Cause: err}) && !samePanic(f.Cause, err) {
		f.warnings += fmt.Sprintf("\n  diagnostic replay did not reproduce the failure, it ended with: %s", withoutStack(err))
	}
	f.formatDetails()
}

// incomplete adds the exit of a callback to the report that it cut short.
func (f *Failure) incomplete(exit error) {
	f.warnings += "\n  incomplete report: " + withoutStack(exit)
	f.formatDetails()
}

// formatDetails renders the diagnostic events and blocked actors in the order
// they appear in the report.
func (f *Failure) formatDetails() {
	var b strings.Builder
	for _, e := range f.Events {
		if e.Site == "" && len(e.Sync) == 0 && len(e.Changes) == 0 {
			continue
		}
		fmt.Fprintf(&b, "\n  %d. %s %s", e.Step, e.Choice, e.Site)
		for _, op := range e.Sync {
			fmt.Fprintf(&b, " [%s]", op)
		}
		for _, d := range e.Changes {
			fmt.Fprintf(&b, " %s=%s→%s", d.Field, d.Before, d.After)
		}
	}
	for _, wait := range f.Waits {
		fmt.Fprintf(&b, "\n  %s", wait)
	}
	b.WriteString(f.warnings)
	f.Details = b.String()
}

// sourceSite holds the actor name and return address until a failure needs a
// source location.
type sourceSite struct {
	name string
	pc   uintptr
}

// String resolves the actor's return address to a file and line when
// available.
func (site sourceSite) String() string {
	if site.pc == 0 {
		return site.name
	}
	frame, _ := runtime.CallersFrames([]uintptr{site.pc}).Next()
	return fmt.Sprintf("%s ./%s:%d", site.name, filepath.Base(frame.File), frame.Line)
}

// Location renders the selected frame before a step, including unchanged
// locals. Separate the actor label from the source with " ./", as in
// "worker ./queue.go:42".
func Location(site string, frame any) string {
	mark := strings.LastIndex(site, " ./")
	// A frame value can also contain a position. Escape a misleading
	// label while we still know where the actual position starts.
	if mark >= 0 && frameSource.MatchString(site[:mark]) {
		label := strings.ReplaceAll(strconv.Quote(site[:mark]), " ./", `\x20./`)
		site = label + site[mark:]
	}
	return fmt.Sprintf("%s %+v", site, frame)
}

// MinimizeInputs tries smaller inputs in the order suggested by smaller.
// The input and each candidate must be comparable and contain no NaN,
// including in interface fields.
// For each input, run must build a fresh model and return its Explore
// error. The result pairs a reduced input with a failure that
// [Failure.Matches] the original. Searches called synchronously by run ignore
// -schedtest.replay, since the flag holds a schedule for one input.
func MinimizeInputs[Case comparable](input Case, smaller func(Case) []Case, run func(Case) error) (Case, error) {
	check := statekey.NeedsCheck(reflect.TypeFor[Case]())
	type key struct {
		value Case
		signs string
	}
	keyOf := func(x Case, what string) (key, error) {
		k := key{value: x}
		if check {
			if !statekey.Valid(x) {
				return key{}, fmt.Errorf("schedtest: %s must be comparable and contain no NaN", what)
			}
			k.signs = statekey.Signs(x)
		}
		return k, nil
	}
	first, err := keyOf(input, "input")
	if err != nil {
		return input, err
	}
	search := func(x Case) error { return command.SearchFresh(func() error { return run(x) }) }
	result := search(input)
	f, ok := SearchFailure(result)
	if !ok || !ModelFailure(f.Cause) {
		return input, result
	}
	tried := map[key]bool{first: true}
	for len(tried) <= 256 {
		changed := false
		for _, candidate := range smaller(input) {
			k, err := keyOf(candidate, "candidate")
			if err != nil {
				return input, err
			}
			if tried[k] {
				continue
			}
			if len(tried) > 256 {
				break
			}
			tried[k] = true
			err = search(candidate)
			if f.Matches(err) {
				input, result = candidate, err
				changed = true
				break
			}
		}
		if !changed {
			break
		}
	}
	return input, result
}

// ReplayLimits returns the options needed to repeat a model failure.
func ReplayLimits(f *Failure) Options { return Options{Stutter: f.stutter, MaxSteps: f.requestLimit} }

// MissedPredicate reports a failed expectation in a replay script.
func MissedPredicate(f *Failure) bool { return f.script != nil && f.script.Missed }

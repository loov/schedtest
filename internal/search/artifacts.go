package search

import (
	"bytes"
	_ "embed"
	"encoding/base64"
	"fmt"
	"html/template"
	"io"
	"net/url"
	"path"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"
	"unicode/utf8"

	"github.com/loov/schedtest/internal/gosource"
)

// events returns the diagnostic replay or, if unavailable, the choices that
// ran.
func (f *Failure) events() []Event {
	if len(f.Events) != 0 {
		return f.Events
	}
	var events []Event
	for i, c := range Ran(f) {
		events = append(events, Event{Step: i + 1, Choice: c})
	}
	return events
}

// actorName labels negative actor IDs as clock advances.
func actorName(id int) string {
	if id < 0 {
		return "clock"
	}
	return fmt.Sprintf("actor %d", id)
}

// CausalChain returns the selected step and its recorded dependencies
// in schedule order. Step numbers start at one.
func (f *Failure) CausalChain(step int) []Event {
	events := f.events()
	if step < 1 || step > len(events) {
		return nil
	}
	included := make([]bool, step+1)
	included[step] = true
	var chain []Event
	for n := step; n > 0; n-- {
		if !included[n] {
			continue
		}
		e := events[n-1]
		chain = append(chain, e)
		for _, p := range e.Causes {
			if p > 0 && p < n {
				included[p] = true
			}
		}
	}
	slices.Reverse(chain)
	return chain
}

// Timeline prints one column per actor and the changes at each step.
func (f *Failure) Timeline() string {
	events := f.events()
	var ids []int
	for _, e := range events {
		if !slices.Contains(ids, e.Choice.Actor) {
			ids = append(ids, e.Choice.Actor)
		}
	}
	slices.Sort(ids)
	// Tabs and newlines in labels or values would break the columns.
	cell := strings.NewReplacer("\r", `\r`, "\xff", `\xff`, "\t", `\t`, "\n", "\\n", "\v", "\\v", "\f", "\\f").Replace
	var out strings.Builder
	w := tabwriter.NewWriter(&out, 0, 4, 2, ' ', 0)
	fmt.Fprint(w, "step")
	for _, id := range ids {
		fmt.Fprintf(w, "\t%s", actorName(id))
	}
	fmt.Fprintln(w, "\tchanges")
	for _, e := range events {
		fmt.Fprint(w, e.Step)
		for _, id := range ids {
			fmt.Fprint(w, "\t")
			if id == e.Choice.Actor {
				if id < 0 {
					fmt.Fprint(w, e.Choice.Delay)
				} else {
					fmt.Fprintf(w, "%s/%d", cell(e.Choice.Label), e.Choice.Variant)
				}
			}
		}
		var notes []string
		for _, d := range e.Changes {
			notes = append(notes, cell(d.Field+"="+d.After))
		}
		for _, op := range e.Sync {
			notes = append(notes, "["+cell(op)+"]")
		}
		fmt.Fprintf(w, "\t%s\n", strings.Join(notes, " "))
	}
	w.Flush()
	return out.String()
}

// WriteRegression emits a Go test that replays this failure against a
// named, zero-argument plan constructor in the same package. Native
// failures use Plan.Replay and require a matching Setup.
func (f *Failure) WriteRegression(w io.Writer, pkg, test, constructor string) error {
	if f.script != nil {
		return fmt.Errorf("schedtest: use WriteScenario to preserve script commands")
	}
	method := "Test"
	if f.native {
		method = "Replay"
	}
	return f.writeTest(w, pkg, test, constructor, constructor+"()."+method+"(t,opts)", gosource.MachinePath)
}

// configSource omits zero fields and protects booleans from shadowing.
func configSource(cfg ModelConfig, setup string) (string, error) {
	var b strings.Builder
	b.WriteString("schedtest.ModelConfig{")
	v := reflect.ValueOf(cfg)
	for i := range v.NumField() {
		field := v.Field(i)
		if field.IsZero() {
			continue
		}
		b.WriteString(v.Type().Field(i).Name + ":")
		// A composite literal includes its type. All map and slice
		// fields use string and Overlay also spells out uint8.
		switch {
		case field.Kind() == reflect.Bool:
			b.WriteString(gosource.Bool(field.Bool()))
		case setup == "string" && (field.Kind() == reflect.Map || field.Kind() == reflect.Slice),
			setup == "uint8" && field.Type() == reflect.TypeFor[map[string][]byte]():
			return "", fmt.Errorf("schedtest: setup %s hides a builtin type in ModelConfig.%s", setup, v.Type().Field(i).Name)
		default:
			fmt.Fprintf(&b, "%#v", field.Interface())
		}
		b.WriteByte(',')
	}
	b.WriteByte('}')
	return b.String(), nil
}

// WriteScenario writes a replay test for a named setup in the same
// package. It includes the shortest known schedule. Native failures
// use native.Check and ignore cfg. Model failures declare cfg before running
// the compiled test.
// Script failures replay the commands, including predicate checks.
func (f *Failure) WriteScenario(w io.Writer, pkg, test, setup string, cfg ModelConfig) error {
	if f.native {
		return f.writeTest(w, pkg, test, setup, "native.Check(t,"+setup+",opts)", gosource.NativePath)
	}
	config, err := configSource(cfg, setup)
	if err != nil {
		return err
	}
	if f.script != nil {
		return f.script.writeScenario(w, pkg, test, setup, config, f.Cause)
	}
	call := scenarioBody(config, "cfg.Check(t,"+setup+",opts)")
	return f.writeTest(w, pkg, test, setup, call, gosource.SchedtestPath)
}

func scenarioBody(config string, body string) string {
	body = "schedtest.RunWithVariants(t, []schedtest.ModelConfig{cfg}, func(t *testing.T){\n" + body + "\n})"
	return "cfg := " + config + "\n" + body
}

func (s *scriptFailure) writeScenario(w io.Writer, pkg, test, setup, config string, cause error) error {
	if setup == "nil" {
		return fmt.Errorf("schedtest: setup nil hides nil in the script checks")
	}
	// Script replay has no path limit, only progress depends on fairness.
	if s.check && s.customFair && needsFairActions(cause) {
		return fmt.Errorf("schedtest: cannot generate custom FairActions for a script")
	}
	var body strings.Builder
	var imports string
	fmt.Fprintf(&body, "m,err:=cfg.Compile(%s)\nif err!=nil {t.Fatal(err)}\n", setup)
	fmt.Fprintf(&body, "script:=schedtest.Script{MaxSteps:%d,WeakFair:%s}\n", s.maxSteps, gosource.Bool(s.weakFair))
	for _, c := range s.commands {
		if c.kind == advanceClock {
			imports = "time"
			fmt.Fprintf(&body, "script.Advance(%s)\n", durationSource(c.delay))
		} else {
			fmt.Fprintf(&body, "script.%s\n", c)
		}
	}
	if s.check {
		body.WriteString("script.Check(t,m)")
	} else {
		body.WriteString("if _,err:=script.Resolve(m);err!=nil {t.Fatal(err)}")
	}
	source := gosource.Regression{Package: pkg, Test: test, Target: setup, Import: imports, Body: scenarioBody(config, body.String())}
	if err := source.WriteBody(w); err != nil {
		return fmt.Errorf("schedtest: %w", err)
	}
	return nil
}

// durationSource writes d as a Go expression in the largest unit that
// divides it, such as 2 * time.Second.
func durationSource(d time.Duration) string {
	units := []struct {
		d    time.Duration
		name string
	}{{time.Hour, "Hour"}, {time.Minute, "Minute"}, {time.Second, "Second"}, {time.Millisecond, "Millisecond"}, {time.Microsecond, "Microsecond"}}
	for _, u := range units {
		if d%u.d == 0 {
			return fmt.Sprintf("%d*time.%s", d/u.d, u.name)
		}
	}
	return fmt.Sprintf("%d*time.Nanosecond", d)
}

// writeTest writes a Go test that replays the shortest known failing schedule
// under the options that made it fail.
func (f *Failure) writeTest(w io.Writer, pkg, test, setup, call, runner string) error {
	opts, err := f.replayOptions(path.Base(runner))
	if err != nil {
		return err
	}
	r := gosource.Regression{Package: pkg, Test: test, Target: setup, Runner: runner, Body: "opts:=" + opts + "\n" + call}
	if err := r.WriteBody(w); err != nil {
		return fmt.Errorf("schedtest: %w", err)
	}
	return nil
}

func needsFairActions(cause error) bool {
	p, ok := Find[*PanicFailure](cause)
	return ok && p.responseCheck || progressFailure(cause)
}

// ReplayOptions returns an Options expression in Go source that replays the
// shortest known failing schedule under the options that made it fail. Use it
// to generate a regression test that WriteRegression and WriteScenario do not
// cover. A FairActions callback has no source. Omitting it can turn a
// step limit into a progress failure, since replay checks progress first.
func (f *Failure) ReplayOptions() (string, error) {
	return f.replayOptions("schedtest")
}

func (f *Failure) replayOptions(pkg string) (string, error) {
	if p, ok := Find[*PanicFailure](f.Cause); ok && p.callback == TraceCallback {
		return "", fmt.Errorf("schedtest: cannot generate a failing Trace callback")
	}
	path := f.Reproducer()
	switch {
	case path == nil:
		return "", fmt.Errorf("schedtest: missing regression schedule")
	case f.script != nil && f.script.predicate:
		return "", fmt.Errorf("schedtest: use WriteScenario to preserve the failing script predicate")
	case f.script != nil && !ModelFailure(f.Cause):
		return "", fmt.Errorf("schedtest: a schedule cannot replay the unmet expectation of a script")
	case f.customFair && (needsFairActions(ReportCause(f)) || Has[PathLimit](f.Cause)):
		return "", fmt.Errorf("schedtest: cannot generate custom FairActions for a progress check or step limit")
	}
	// Leave room for another step unless the limit mattered. Polling
	// offers or pending responses at the limit can itself panic.
	steps := max(DefaultMaxSteps, len(path)+1)
	if f.requestLimit > 0 {
		steps = f.requestLimit
	} else if limit, ok := Find[PathLimit](f.Cause); ok {
		steps = int(limit)
	}
	opts := fmt.Sprintf("%s.Options{Schedule:%q,MaxSteps:%d", pkg, Schedule(path), steps)
	if f.nativeAudit {
		opts += ",Audit:" + gosource.Bool(true)
	}
	if f.stutter {
		opts += ",Stutter:" + gosource.Bool(true)
	}
	if f.weakFair {
		opts += ",WeakFair:" + gosource.Bool(true)
	}
	if f.nativeBound != nil {
		// Both new and int can be shadowed in the destination package.
		return fmt.Sprintf("func()%s.Options{bound:=%d;return %s,PreemptionBound:&bound}}()", pkg, *f.nativeBound, opts), nil
	}
	return opts + "}", nil
}

// reportData preserves invalid UTF-8 bytes that JSON would replace
// with the same rune. Quote all names or all values together so that
// literal escapes stay distinct across steps.
func (f *Failure) reportData() ([]Event, *StateGraph) {
	events, graph := f.events(), f.Graph
	var fields, values, labels bool
	if graph != nil {
		for _, edge := range graph.edges {
			labels = labels || !utf8.ValidString(edge.choice.Label)
		}
	}
	for _, event := range events {
		labels = labels || !utf8.ValidString(event.Choice.Label)
		for _, d := range event.Changes {
			fields = fields || !utf8.ValidString(d.Field)
			values = values || !utf8.ValidString(d.Before) || !utf8.ValidString(d.After)
		}
	}
	if !fields && !values && !labels {
		return events, graph
	}
	if labels && graph != nil {
		g := *graph
		g.edges = slices.Clone(g.edges)
		for i := range g.edges {
			g.edges[i].choice.Label = strconv.Quote(g.edges[i].choice.Label)
		}
		graph = &g
	}
	out := slices.Clone(events)
	for i, event := range events {
		if labels {
			out[i].Choice.Label = strconv.Quote(event.Choice.Label)
		}
		if !fields && !values {
			continue
		}
		out[i].Changes = slices.Clone(event.Changes)
		for k, d := range event.Changes {
			if fields {
				out[i].Changes[k].Field = strconv.Quote(d.Field)
			}
			if values {
				out[i].Changes[k].Before = strconv.Quote(d.Before)
				out[i].Changes[k].After = strconv.Quote(d.After)
			}
		}
	}
	return out, graph
}

// WriteHTML writes a self-contained report. It includes state values that
// may contain private test data.
func (f *Failure) WriteHTML(w io.Writer) error {
	events, stateGraph := f.reportData()
	last := map[string]Event{}
	tracked := false
	for _, e := range events {
		tracked = tracked || e.Causes != nil
		for _, d := range e.Changes {
			last[d.Field] = e
		}
	}
	wait, err := diagramURL(f.WriteWaitGraph)
	if err != nil {
		return err
	}
	graph, err := diagramURL(stateGraph.WriteSVG)
	if err != nil {
		return err
	}
	// branch pairs a graph edge with the schedule token for selecting it in the
	// report.
	type branch struct {
		From, To     int
		Label, Token string
		Failing      bool
	}
	var branches []branch
	if stateGraph != nil {
		for _, e := range stateGraph.edges {
			branches = append(branches, branch{e.from, e.to, e.choice.String(), Schedule([]Choice{e.choice}), e.failing})
		}
	}
	// The heading keeps the script context and the first line of the
	// cause. A linearizability history or explanation follows below it.
	cause := "No cause recorded"
	if err := ReportCause(f); err != nil {
		cause = err.Error()
	}
	cause += f.warnings
	if f.script != nil {
		cause = f.script.context + ": " + cause
	}
	cause = strings.ToValidUTF8(cause, "�")
	title, _, _ := strings.Cut(cause, "\n")
	if len(title) > 200 {
		cut := 200
		for !utf8.RuneStart(title[cut]) {
			cut--
		}
		title = title[:cut] + "…"
	}
	if title == cause {
		cause = ""
	}
	return reportTemplate.Execute(w, struct {
		Branches              []branch
		WaitGraph, StateGraph template.URL
		*Failure
		Title, Detail, Replay string
		Steps                 []Event
		Last                  map[string]Event
		Tracked               bool
	}{branches, wait, graph, f, title, cause, replayFlagText(f.Reproducer()), events, last, tracked})
}

// diagramURL embeds a nonempty SVG drawing in a data URL for the offline
// report.
func diagramURL(draw func(io.Writer) error) (template.URL, error) {
	var buf bytes.Buffer
	if err := draw(&buf); err != nil {
		return "", err
	}
	if buf.Len() == 0 {
		return "", nil
	}
	return template.URL("data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())), nil
}

// File names can contain spaces. A slash separates an actor label
// from the name so that the last word alone never becomes a link.
const sourcePosition = `([^/\\:\n]+[.]go):([0-9]+)`

var sourceLocation = regexp.MustCompile(`(?:^|[/\\])` + sourcePosition)

// A native site ends at the line number. Location follows it with a
// generated frame and quotes any label that imitates that boundary.
var nativeSource = regexp.MustCompile(` [.]/` + sourcePosition + `$`)
var frameSource = regexp.MustCompile(` [.]/` + sourcePosition + ` \{`)

// sourceLink splits a site into text before the location, filename, line and
// remaining text. It returns nil if there is no Go location.
func sourceLink(site string) []string {
	if loc := nativeSource.FindStringSubmatchIndex(site); loc != nil {
		return splitSource(site, loc)
	}
	return splitSource(site, frameSource.FindStringSubmatchIndex(site))
}

// Stack sites start with the actual location. An actor label can have
// the same text as a stack including its source, so use the producer.
func reportSource(f *Failure, site string) []string {
	if f.stackSites {
		return splitSource(site, nil)
	}
	return sourceLink(site)
}

func splitSource(site string, loc []int) []string {
	if loc == nil {
		loc = sourceLocation.FindStringSubmatchIndex(site)
	}
	if loc == nil {
		return nil
	}
	return []string{site[:loc[2]], site[loc[2]:loc[3]], site[loc[4]:loc[5]], site[loc[5]:]}
}

//go:embed report.html
var reportHTML string

var reportTemplate = template.Must(template.New("report").Funcs(template.FuncMap{"actor": actorName, "source": reportSource, "segment": url.PathEscape}).Parse(reportHTML))

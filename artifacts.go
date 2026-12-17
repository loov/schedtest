package schedtest

import (
	"bytes"
	_ "embed"
	"encoding/base64"
	"fmt"
	"html/template"
	"io"
	"regexp"
	"slices"
	"strings"
	"text/tabwriter"

	"github.com/loov/schedtest/internal/gosource"
)

// events returns the diagnostic replay or, if unavailable, the choices in the
// reproducer.
func (f *Failure) events() []Event {
	if len(f.Events) != 0 {
		return f.Events
	}
	var events []Event
	for i, c := range f.Reproducer() {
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
	if step < 1 || step > len(f.Events) {
		return nil
	}
	included := make([]bool, step+1)
	included[step] = true
	var chain []Event
	for n := step; n > 0; n-- {
		if !included[n] {
			continue
		}
		e := f.Events[n-1]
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
					fmt.Fprintf(w, "%s/%d", e.Choice.Label, e.Choice.Variant)
				}
			}
		}
		fmt.Fprint(w, "\t")
		for _, d := range e.Changes {
			fmt.Fprintf(w, "%s=%s ", d.Field, d.After)
		}
		fmt.Fprint(w, strings.Join(e.Sync, ", "))
		fmt.Fprintln(w)
	}
	w.Flush()
	return out.String()
}

// WriteRegression emits a Go test that replays this failure against a
// named, zero-argument plan constructor in the same package.
func (f *Failure) WriteRegression(w io.Writer, pkg, test, constructor string) error {
	if f.script != nil {
		return fmt.Errorf("schedtest: use WriteScenario to preserve script commands")
	}
	return f.writeTest(w, pkg, test, constructor, constructor+"().Test(t,opts)")
}

// WriteScenario writes a replay test for a named setup in the same
// package. It includes the model settings and shortest known schedule.
// Script failures replay the commands, including predicate checks.
func (f *Failure) WriteScenario(w io.Writer, pkg, test, setup string, cfg ModelConfig) error {
	if f.script != nil {
		return f.script.writeScenario(w, pkg, test, setup, cfg)
	}
	call := fmt.Sprintf("cfg := %#v\ncfg.Check(t,%s,opts)", cfg, setup)
	return f.writeTest(w, pkg, test, setup, call)
}

func (s *scriptFailure) writeScenario(w io.Writer, pkg, test, setup string, cfg ModelConfig) error {
	if s.check && s.customFair {
		return fmt.Errorf("schedtest: cannot generate custom FairActions for a script")
	}
	var body strings.Builder
	fmt.Fprintf(&body, "cfg := %#v\nm,err:=cfg.Compile(%s)\nif err!=nil {t.Fatal(err)}\n", cfg, setup)
	fmt.Fprintf(&body, "script:=schedtest.Script{MaxSteps:%d,WeakFair:%t}\n", s.maxSteps, s.weakFair)
	for _, c := range s.commands {
		if c.kind == advanceClock {
			fmt.Fprintf(&body, "script.Advance(%d)\n", c.delay)
		} else {
			fmt.Fprintf(&body, "script.%s\n", c)
		}
	}
	if s.check {
		body.WriteString("script.Check(t,m)")
	} else {
		body.WriteString("if _,err:=script.Resolve(m);err!=nil {t.Fatal(err)}")
	}
	source := gosource.Regression{Package: pkg, Test: test, Target: setup, Body: body.String()}
	return source.WriteBody(w)
}

// writeTest writes a Go test that replays the shortest known failing schedule.
func (f *Failure) writeTest(w io.Writer, pkg, test, setup, call string) error {
	path := f.Reproducer()
	testFile := gosource.Regression{Package: pkg, Test: test, Target: setup, Body: call}
	return testFile.Write(w, Schedule(path), len(path))
}

// WriteHTML writes a self-contained report. It includes state values that
// may contain private test data.
func (f *Failure) WriteHTML(w io.Writer) error {
	events := f.events()
	last := map[string]Event{}
	for _, e := range events {
		for _, d := range e.Changes {
			last[d.Field] = e
		}
	}
	t, err := template.New("report").Funcs(template.FuncMap{"actor": actorName, "source": sourceLink}).Parse(reportHTML)
	if err != nil {
		return err
	}
	wait, err := diagramURL(f.WriteWaitGraph)
	if err != nil {
		return err
	}
	graph, err := diagramURL(f.Graph.WriteSVG)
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
	if f.Graph != nil {
		for _, e := range f.Graph.edges {
			branches = append(branches, branch{e.from, e.to, e.choice.String(), Schedule([]Choice{e.choice}), e.failing})
		}
	}
	return t.Execute(w, struct {
		Branches              []branch
		WaitGraph, StateGraph template.URL
		*Failure
		Schedule string
		Steps    []Event
		Last     map[string]Event
	}{branches, wait, graph, f, Schedule(f.Reproducer()), events, last})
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

var sourceLocation = regexp.MustCompile(`([a-zA-Z0-9_.-]+[.]go):([0-9]+)`)

// sourceLink splits a site into text before the location, filename, line and
// remaining text. It returns nil if there is no Go location.
func sourceLink(site string) []string {
	loc := sourceLocation.FindStringSubmatchIndex(site)
	if loc == nil {
		return nil
	}
	return []string{site[:loc[0]], site[loc[2]:loc[3]], site[loc[4]:loc[5]], site[loc[1]:]}
}

//go:embed report.html
var reportHTML string

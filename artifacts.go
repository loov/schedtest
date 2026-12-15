package schedtest

import (
	"bytes"
	_ "embed"
	"encoding/base64"
	"fmt"
	"go/format"
	"go/token"
	"html/template"
	"io"
	"regexp"
	"slices"
	"strings"
	"text/tabwriter"
	"unicode"
	"unicode/utf8"

	"github.com/loov/schedtest/internal/scheduler"
)

// Event is one step in the diagnostic replay. Site describes the
// selected frame immediately before the operation.
type Event = scheduler.Event

// Change records how a field differed at the end of one step.
type Change = scheduler.Change

func (f *Failure) reproducer() []Choice {
	if f.Shorter != nil {
		return f.Shorter
	}
	if f.requested != nil {
		return f.requested
	}
	return f.Path
}

func (f *Failure) events() []Event {
	if len(f.Events) != 0 {
		return f.Events
	}
	var events []Event
	for i, c := range f.reproducer() {
		events = append(events, Event{Step: i + 1, Choice: c})
	}
	return events
}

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
	return f.writeTest(w, pkg, test, constructor, "schedtest.Test(t,"+constructor+"(),schedtest.WithOptions(opts))")
}

// WriteScenario writes a replay test for a named setup in the same
// package. It includes the model settings and shortest known schedule.
func (f *Failure) WriteScenario(w io.Writer, pkg, test, setup string, cfg ModelConfig) error {
	call := fmt.Sprintf("cfg := %#v\ncfg.Check(t,%s,schedtest.WithOptions(opts))", cfg, setup)
	return f.writeTest(w, pkg, test, setup, call)
}

func (f *Failure) writeTest(w io.Writer, pkg, test, setup, call string) error {
	for _, s := range []string{pkg, test, setup} {
		if !token.IsIdentifier(s) || s == "_" {
			return fmt.Errorf("invalid Go identifier %q", s)
		}
	}
	path := f.reproducer()
	suffix, ok := strings.CutPrefix(test, "Test")
	first, _ := utf8.DecodeRuneInString(suffix)
	if !ok || unicode.IsLower(first) || len(path) == 0 {
		return fmt.Errorf("expected a Test name and nonempty reproducer")
	}
	src, err := format.Source([]byte(fmt.Sprintf(`package %s
 import("testing"; "github.com/loov/schedtest")
 func %s(t *testing.T){
 opts:=schedtest.Options{Schedule:%q,MaxSteps:%d}
 %s
 }`, pkg, test, Schedule(path), max(1000, len(path)), call)))
	if err != nil {
		return err
	}
	_, err = w.Write(src)
	return err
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
	}{branches, wait, graph, f, Schedule(f.reproducer()), events, last})
}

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

func sourceLink(site string) []string {
	loc := sourceLocation.FindStringSubmatchIndex(site)
	if loc == nil {
		return nil
	}
	return []string{site[:loc[0]], site[loc[2]:loc[3]], site[loc[4]:loc[5]], site[loc[1]:]}
}

//go:embed report.html
var reportHTML string

package schedtest

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"go/format"
	"go/token"
	"html/template"
	"io"
	"slices"
	"strings"
	"text/tabwriter"
	"unicode"
	"unicode/utf8"
)

// Event is one step in the diagnostic replay. Site describes the
// selected frame immediately before the operation.
type Event struct {
	Step    int
	Choice  Choice
	Site    string
	Changes []Change
	Sync    []string
}

// Change records how a field differed at the end of one step.
type Change struct{ Field, Before, After string }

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
	for _, s := range []string{pkg, test, constructor} {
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
 schedtest.Test(t,%s(),schedtest.WithOptions(schedtest.Options{Schedule:%q,MaxSteps:%d}))
 }`, pkg, test, constructor, Schedule(path), max(1000, len(path)))))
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
	t, err := template.New("report").Funcs(template.FuncMap{"actor": actorName}).Parse(reportHTML)
	if err != nil {
		return err
	}
	var graph bytes.Buffer
	if err := f.WriteWaitGraph(&graph); err != nil {
		return err
	}
	var diagram template.URL
	if graph.Len() > 0 {
		diagram = template.URL("data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString(graph.Bytes()))
	}
	return t.Execute(w, struct {
		Diagram  template.URL
		Cause    error
		Schedule string
		Events   []Event
		Last     map[string]Event
		Waits    []string
	}{diagram, f.Cause, Schedule(f.reproducer()), events, last, f.Waits})
}

const reportHTML = `<!doctype html>
<html lang="en"><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>schedtest failure</title>
<style>
body{font:16px/1.5 system-ui;color:#17283b;max-width:76rem;margin:auto;padding:2rem}
code,input,td{font:14px/1.6 monospace;overflow-wrap:anywhere}input{padding:.5rem;width:90%;margin:1rem 0}
table{width:100%;border-collapse:collapse;text-align:left}th{background:#e5edf5}
th,td{padding:.6rem;vertical-align:top;border-bottom:1px solid #dfe5ec}
tr:target{background:#fff0c7}h1{font-size:1.6rem;color:#932d20}a{color:#145398}
</style>
<h1>{{.Cause}}</h1>
<code>-schedtest.replay={{.Schedule}}</code>
{{if .Diagram}}<h2>Wait graph</h2><img style="max-width:100%" alt="Wait graph" src="{{.Diagram}}">{{end}}
{{if .Waits}}<h2>Blocked actors</h2>{{range .Waits}}<div>{{.}}</div>{{end}}{{end}}
<details><summary>Last change to each field</summary>
{{range $field,$e:=.Last}}<div><a href="#step-{{$e.Step}}">{{$field}}</a> · step {{$e.Step}} · {{$e.Site}}</div>{{end}}</details>
<label>Filter steps <input id="filter" type="search" placeholder="actor, location or field"></label>
<table><thead><tr><th>Step<th>Actor<th>Operation<th>Location and frame<th>Changed fields</thead>
<tbody>{{range .Events}}<tr id="step-{{.Step}}"><td>{{.Step}}<td>{{actor .Choice.Actor}}<td>{{.Choice}}<td>{{.Site}}<td>
{{range .Sync}}<div>{{.}}</div>{{end}}{{range .Changes}}<div>{{.Field}} &nbsp; {{.Before}} → {{.After}}</div>{{end}}</tr>{{end}}</tbody></table>
<script>
const input=document.querySelector('#filter')
function filter(){for(const row of document.querySelectorAll('tbody tr'))row.hidden=!row.textContent.toLowerCase().includes(input.value.toLowerCase())}
input.addEventListener('input',filter)
document.querySelectorAll('a').forEach(a=>a.addEventListener('click',()=>{input.value='';filter()}))
</script></html>`

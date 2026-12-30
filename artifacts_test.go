package schedtest

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"go/parser"
	"go/token"
	"html"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// TestArtifacts checks escaping and source links in failure reports and parses
// the generated replay test.
func TestArtifacts(t *testing.T) {
	// state exposes a counter change in the failing step.
	type state struct{ Counter int }
	m := Machine[state]{Actors: 1,
		Offer:  func(s state, id int) (string, int) { return "<script>unsafe()</script>", 1 },
		Resume: func(s state, c Choice) state { s.Counter++; return s },
		Site:   func(state, int) string { return "write ./actor.go:8" },
		Check:  func(s state) error { return Violation("bad <input>") },
	}
	_, err := m.Explore(Options{})
	f, ok := errors.AsType[*Failure](err)
	if !ok {
		t.Fatal(err)
	}
	var b bytes.Buffer
	if err := f.WriteHTML(&b); err != nil || strings.Contains(b.String(), "<script>unsafe") || !strings.Contains(b.String(), "actor.go:8") || !strings.Contains(b.String(), "./actor.go#L8") || !strings.Contains(b.String(), "Counter") {
		t.Fatal(err)
	}
	if text := f.Timeline(); !strings.Contains(text, "Counter") || !strings.Contains(text, "actor 0") {
		t.Fatal(text)
	}
	b.Reset()
	if err := f.WriteRegression(&b, "demo", "TestFound", "NewCounter"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.String(), "NewCounter().Test(t, opts)") {
		t.Fatal(b.String())
	}
	if _, err := parser.ParseFile(token.NewFileSet(), "repro_test.go", b.Bytes(), 0); err != nil {
		t.Fatal(err)
	}
}

// TestDiscoverableRegression rejects regression names that Go would skip
// during test discovery.
func TestDiscoverableRegression(t *testing.T) {
	f := Failure{Path: []Choice{{Actor: 0}}}
	for _, name := range []string{"Testcounter", "Testä"} {
		if err := f.WriteRegression(new(bytes.Buffer), "demo", name, "NewCounter"); err == nil {
			t.Error(name)
		}
	}
}

// TestCausalChain checks that tracing a failure follows only the recorded
// causes.
func TestCausalChain(t *testing.T) {
	f := Failure{Events: []Event{{Step: 1}, {Step: 2}, {Step: 3, Causes: []int{1}}, {Step: 4, Causes: []int{1, 3}}}}
	chain := f.CausalChain(4)
	if len(chain) != 3 || chain[0].Step != 1 || chain[1].Step != 3 || chain[2].Step != 4 || f.CausalChain(5) != nil {
		t.Fatal(chain)
	}
}

// TestScenarioRegression checks that the generated test carries the scenario
// setup and replay options.
func TestScenarioRegression(t *testing.T) {
	f := Failure{Path: []Choice{{Actor: 2}, {Actor: 1}}, Shorter: []Choice{{Actor: 1}}}
	var buf bytes.Buffer
	cfg := ModelConfig{SharedMemory: true, Replace: map[string]string{"pkg.Work": "work"}}
	if err := f.WriteScenario(&buf, "demo", "TestFound", "twoWriters", cfg); err != nil {
		t.Fatal(err)
	}
	for _, part := range []string{"Schedule: \"1\"", "SharedMemory: 0 == 0", "\"pkg.Work\": \"work\"", "cfg.Check(t, twoWriters"} {
		if !strings.Contains(buf.String(), part) {
			t.Fatal(buf.String())
		}
	}
}

// TestRegressionReplaysUnavailableChoice keeps the rejected choice in the
// reproducer even though it never ran.
func TestRegressionReplaysUnavailableChoice(t *testing.T) {
	_, err := twoWriters().Explore(Options{Schedule: "0,2"})
	f, ok := err.(*Failure)
	if !ok || Schedule(f.Path) != "0" || Schedule(f.Reproducer()) != "0,2" {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := f.WriteRegression(&buf, "demo", "TestReplay", "newPlan"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), `Schedule: "0,2"`) {
		t.Fatal(buf.String())
	}
}

// TestReplayOptions checks the step limit of a generated test.
func TestReplayOptions(t *testing.T) {
	for _, tt := range []struct {
		steps int
		cause error
		want  string
	}{
		{3, Violation("x"), "MaxSteps:1000}"},
		{1000, Violation("x"), "MaxSteps:1001}"},
		{3, pathLimit(3), "MaxSteps:3}"},
		{3, pathLimit(2), "MaxSteps:2}"}, // replayed a schedule past the limit
	} {
		f := Failure{Cause: tt.cause, Path: make([]Choice, tt.steps)}
		if got, err := f.ReplayOptions(); err != nil || !strings.HasSuffix(got, tt.want) {
			t.Errorf("%d steps, %v: %s, %v", tt.steps, tt.cause, got, err)
		}
	}
	if _, err := (&Failure{Cause: Violation("x")}).ReplayOptions(); err == nil {
		t.Error("accepted a failure without a schedule")
	}
}

// A bound changes which pending states form a cycle even on a fixed path.
func TestReplayBound(t *testing.T) {
	setup := func(s *Scenario) {
		s.State = func(*State) {}
		s.Eventually(func() bool { return false })
		s.Scheduler.Go(func(a *Actor) {
			for a.Step("tick") {
			}
		})
	}
	for _, bound := range []int{0, 2} {
		opts := Options{MaxSteps: 1, PreemptionBound: new(bound)}
		_, err := Explore(t, setup, opts)
		f, ok := errors.AsType[*Failure](err)
		if !ok || !has[pathLimit](err) {
			t.Fatal(err)
		}
		retry := opts.only(onShrink)
		retry.Schedule = Schedule(f.Reproducer())
		if _, err := Explore(t, setup, retry); !has[pathLimit](err) {
			t.Errorf("shortening changed the failure: %v", err)
		}
		*opts.PreemptionBound = 99
		rerun(t, f, func(o Options) (Stats, error) { return Explore(t, setup, o) })
		src, err := f.ReplayOptions()
		if err != nil || src != fmt.Sprintf(`func()schedtest.Options{bound:=%d;return schedtest.Options{Schedule:"0",MaxSteps:1,PreemptionBound:&bound}}()`, bound) {
			t.Errorf("bound %d: %s, %v", bound, src, err)
		}
	}
}

func TestInitialRegression(t *testing.T) {
	var f Failure
	var buf bytes.Buffer
	if err := f.WriteRegression(&buf, "demo", "TestFound", "newPlan"); err == nil {
		t.Fatal("missing schedule accepted")
	}
	f.Path = []Choice{}
	if err := f.WriteRegression(&buf, "demo", "TestFound", "newPlan"); err != nil || !strings.Contains(buf.String(), `Schedule: "[]"`) {
		t.Fatal(err, buf.String())
	}
}

func TestScriptRegression(t *testing.T) {
	var s Script
	s.Advance(time.Second)
	s.Until("reader", "held")
	s.Expect("done")
	f := Failure{script: &scriptFailure{commands: s.commands, maxSteps: 12, weakFair: true, check: true}}
	var buf bytes.Buffer
	if err := f.WriteRegression(&buf, "demo", "TestFound", "plan"); err == nil {
		t.Fatal("plan dropped script assertions")
	}
	if err := f.WriteScenario(&buf, "demo", "TestFound", "setup", ModelConfig{}); err != nil {
		t.Fatal(err)
	}
	for _, part := range []string{"schedtest.RunWithVariants(t, []schedtest.ModelConfig{cfg}", "MaxSteps: 12", "WeakFair: 0 == 0", "script.Advance(1 * time.Second)", `"time"`, `script.Until("reader", "held")`, `script.Expect("done")`, "script.Check(t, m)"} {
		if !strings.Contains(buf.String(), part) {
			t.Fatalf("missing %s in %s", part, buf.String())
		}
	}
	// A violation does not depend on fairness.
	f.script.customFair = true
	f.Cause = Violation("bad")
	if err := f.WriteScenario(&buf, "demo", "TestFound", "setup", ModelConfig{}); err != nil {
		t.Fatal(err)
	}
	f.Cause = ProgressError{1}
	if err := f.WriteScenario(&buf, "demo", "TestFound", "setup", ModelConfig{}); err == nil {
		t.Fatal("lost FairActions")
	}
}

// TestHTMLHeading checks the report heading, the cause detail and the
// quoted replay flag for an empty schedule.
func TestHTMLHeading(t *testing.T) {
	cause := fmt.Errorf("%w: after calls [0]\n  call 1 returned 2: [history]", Violation("history is not linearizable"))
	f := Failure{Cause: cause, Path: []Choice{}, script: &scriptFailure{context: "script command 1"}}
	var b bytes.Buffer
	if err := f.WriteHTML(&b); err != nil {
		t.Fatal(err)
	}
	html := b.String()
	for _, part := range []string{
		"<h1>script command 1: invariant failed: history is not linearizable: after calls [0]</h1>",
		"call 1 returned 2: [history]</pre>",
		"<code>-schedtest.replay=&#39;[]&#39;</code>",
	} {
		if !strings.Contains(html, part) {
			t.Fatalf("missing %s", part)
		}
	}
	b.Reset()
	f.Path = nil
	if err := f.WriteHTML(&b); err != nil || strings.Contains(b.String(), "<code>-schedtest.replay") {
		t.Fatal(err)
	}
	// A long heading is cut between runes.
	b.Reset()
	f.script = nil
	f.Cause = Fault(strings.Repeat("a", 199) + "é")
	if err := f.WriteHTML(&b); err != nil || !utf8.Valid(b.Bytes()) {
		t.Fatal("heading split a rune", err)
	}
}

func TestMalformedHeading(t *testing.T) {
	f := Failure{Cause: Fault(strings.Repeat("\x80", 201))}
	var b bytes.Buffer
	if err := f.WriteHTML(&b); err != nil || !utf8.Valid(b.Bytes()) {
		t.Fatal(err)
	}
}

// TestTimelineCells keeps tabs and newlines in labels from breaking the
// columns and separates changes from synchronization.
func TestTimelineCells(t *testing.T) {
	f := Failure{Events: []Event{{Step: 1, Choice: Choice{Label: "a\tb\v\r\xff"}, Changes: []Change{{Field: "x", After: "1\n2\f"}}, Sync: []string{"lock mu"}}}}
	text := f.Timeline()
	if strings.Count(text, "\n") != 2 || !strings.Contains(text, `a\tb\v\r\xff/0`) || !strings.Contains(text, `x=1\n2\f [lock mu]`) {
		t.Fatal(text)
	}
}

// TestSourceLink accepts file names outside ASCII letters and digits.
func TestSourceLink(t *testing.T) {
	for site, file := range map[string]string{"run ./a+b.go:3 x": "a+b.go", "run ./~tmp.go:3": "~tmp.go", "run ./grüße.go:3": "grüße.go", "dir/main.go:3": "main.go", "main.go:3 ./log": "main.go"} {
		if link := sourceLink(site); len(link) != 4 || link[1] != file || link[2] != "3" {
			t.Error(site, link)
		}
	}
	if sourceLink("no location") != nil {
		t.Error("matched text without a location")
	}
}

// TestWaitEdgeString covers an unknown owner and the notification history.
func TestWaitEdgeString(t *testing.T) {
	e := WaitEdge{Actor: 1, Resource: "mu@3", Operation: "Lock", AcquiredBy: -1}
	if got := e.String(); got != "actor 1 → Lock mu@3" {
		t.Error(got)
	}
	e = WaitEdge{Actor: 0, Resource: "cond@4", Operation: "Wait", AcquiredBy: 2, Since: 3, LastNotify: 1}
	if got := e.String(); got != "actor 0 → Wait cond@4 → last acquired by actor 2 since step 3 (no signal or broadcast since wait)" {
		t.Error(got)
	}
}

func TestRegressionBooleans(t *testing.T) {
	f := Failure{Path: []Choice{{Actor: 0}}, stutter: true, weakFair: true}
	var buf bytes.Buffer
	cfg := ModelConfig{SharedMemory: true, Replace: map[string]string{"true": "false"}}
	if err := f.WriteScenario(&buf, "demo", "TestFound", "setup", cfg); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(buf.String(), ": true") || strings.Contains(buf.String(), ": false") || !strings.Contains(buf.String(), `"true": "false"`) {
		t.Fatal(&buf)
	}
}

func TestSourceURLs(t *testing.T) {
	for name, want := range map[string]string{"order test.go": "order%20test.go", "a#b.go": "a%23b.go", "a%2fb.go": "a%252fb.go"} {
		f := Failure{Cause: Violation("bad"), Events: []Event{{Step: 1, Site: name + ":42"}}}
		var b strings.Builder
		if err := f.WriteHTML(&b); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(b.String(), `href="./`+want+`#L42"`) {
			t.Errorf("missing link for %q", name)
		}
	}
}

func TestLocationBoundary(t *testing.T) {
	if got := Location("actor with spaces", struct{}{}); got != "actor with spaces {}" {
		t.Errorf("changed actor label to %q", got)
	}
	for site, name := range map[string]string{"actor name ./order test.go:42": "order test.go", "actor name ./file.go:23": "file.go", "load ./old.go:7 ./right file.go:23": "right file.go"} {
		if link := sourceLink(Location(site, struct{}{})); len(link) != 4 || link[1] != name {
			t.Errorf("%q: %v", site, link)
		}
	}
}

func TestScenarioRegressionBuiltins(t *testing.T) {
	for _, tc := range []struct {
		name       string
		cfg        ModelConfig
		script, ok bool
	}{
		{"string", ModelConfig{Replace: map[string]string{}}, false, false},
		{"string", ModelConfig{Reject: []string{"test"}}, true, false},
		{"uint8", ModelConfig{Overlay: map[string][]byte{"a.go": {0}}}, false, false},
		{"nil", ModelConfig{}, true, false},
		{"nil", ModelConfig{}, false, true},
		{"string", ModelConfig{SharedMemory: true}, true, true},
		{"uint8", ModelConfig{Yield: []string{"yield"}}, false, true},
	} {
		f := Failure{Path: []Choice{{}}}
		if tc.script {
			f.script = &scriptFailure{}
		}
		var b bytes.Buffer
		if err := f.WriteScenario(&b, "demo", "TestFound", tc.name, tc.cfg); (err == nil) != tc.ok {
			t.Errorf("%s, script %v: %v\n%s", tc.name, tc.script, err, b.String())
		}
	}
}

func TestCausalChainWithoutSite(t *testing.T) {
	f := Failure{Path: []Choice{{Actor: 2}, {Actor: 3}}}
	if chain := f.CausalChain(2); len(chain) != 1 || chain[0].Choice.Actor != 3 {
		t.Fatal(chain)
	}
}

func TestHTMLWithoutCause(t *testing.T) {
	f := Failure{Path: []Choice{{}}}
	var b bytes.Buffer
	if err := f.WriteHTML(&b); err != nil {
		t.Fatal(err)
	}
}

func TestSourceLinkInLabel(t *testing.T) {
	for _, label := range []string{"literal.go:4", "actor ./old.go:7", "literal.go:4  copy", "copy ./old.go:7  name", "actor ./old.go:7 {label}"} {
		site := Location(label+" ./right file.go:23", struct{}{})
		if link := sourceLink(site); len(link) != 4 || link[1] != "right file.go" || link[2] != "23" {
			t.Error(site, link)
		}
	}
}

func TestHTMLByteChanges(t *testing.T) {
	f := Failure{Cause: Violation("bytes"), Events: []Event{{Step: 1, Changes: []Change{{"a", "\xff", "\xfe"}, {"b", "�", `"\xff"`}}}}}
	_, events := htmlEvents(t, &f)
	seen := map[string]bool{}
	for _, d := range events[0].Changes {
		seen[d.Before] = true
		seen[d.After] = true
	}
	if len(seen) != 4 || f.Events[0].Changes[0].Before != "\xff" {
		t.Fatal(seen, f.Events)
	}
}

func TestHTMLByteFields(t *testing.T) {
	fields := []string{"\xff", "\xfe", "�", `"\xff"`}
	f := Failure{Cause: Violation("bytes")}
	for i, field := range fields {
		f.Events = append(f.Events, Event{Step: i + 1, Changes: []Change{{field, "0", "1"}}})
	}
	page, events := htmlEvents(t, &f)
	for i, name := range fields {
		change := events[i].Changes[0]
		want := strconv.Quote(name)
		if change.Field != want || change.Before != "0" || f.Events[i].Changes[0].Field != name {
			t.Errorf("%d: got %+q, original %+q", i, change, f.Events[i].Changes[0])
		}
		if !strings.Contains(html.UnescapeString(page), fmt.Sprintf(`href="#step-%d">%s</a>`, i+1, want)) {
			t.Errorf("missing last change for %s", want)
		}
	}
}

func htmlEvents(t *testing.T, f *Failure) (string, []Event) {
	t.Helper()
	var b strings.Builder
	if err := f.WriteHTML(&b); err != nil {
		t.Fatal(err)
	}
	_, src, ok := strings.Cut(b.String(), "const events=")
	if !ok {
		t.Fatal("missing event data")
	}
	var events []Event
	if err := json.NewDecoder(strings.NewReader(src)).Decode(&events); err != nil {
		t.Fatal(err)
	}
	return b.String(), events
}

func TestSourceLinkInFrame(t *testing.T) {
	for _, tt := range []struct {
		stack bool
		site  string
	}{
		{false, Location("read ./right.go:23", struct{ Path string }{" ./wrong.go:9"})},
		{false, Location("actor ./old.go:7 ./right.go:23", struct{ Path string }{" ./wrong.go:9 {"})},
		{true, "right.go:23 read  a.Step(\"go ./wrong.go:9\")"},
		{true, "right.go:23 read  value++ // ./wrong.go:9"},
		{true, "right.go:23 read x=\" ./wrong.go:9\"  value++"},
	} {
		site := tt.site
		link := reportSource(&Failure{stackSites: tt.stack}, site)
		if len(link) != 4 || link[1] != "right.go" || link[2] != "23" || link[0]+link[1]+":"+link[2]+link[3] != site {
			t.Errorf("%q: %v", site, link)
		}
	}
}

func TestSourceLinkOrigin(t *testing.T) {
	// The same text can be a native label and position or an interpreted
	// stack followed by a line of Go source. Only the producer knows.
	const site = "literal.go:4 load  // ./right.go:23"
	for _, stack := range []bool{false, true} {
		f := Failure{Cause: Violation("bad"), Events: []Event{{Site: site}}}
		f.stackSites = stack
		want := "right.go#L23"
		if stack {
			want = "literal.go#L4"
		}
		var b bytes.Buffer
		if err := f.WriteHTML(&b); err != nil || !strings.Contains(b.String(), "href=\"./"+want+"\"") {
			t.Errorf("want %s, error %v", want, err)
		}
	}
}

func TestReplayAudit(t *testing.T) {
	setup := func(s *Scenario) {
		var f Fragment
		n := 0
		s.State = func(st *State) { f.Append(st, func(st *State) { st.Int(n) }) }
		s.Go("write", func(*Actor) { n++ })
	}
	opts := Options{Audit: true}
	_, err := Explore(t, setup, opts)
	f, ok := errors.AsType[*Failure](err)
	if !ok || !has[*panicFailure](err) {
		t.Fatal(err)
	}
	src, err := f.ReplayOptions()
	if err != nil || src != `schedtest.Options{Schedule:"0",MaxSteps:1000,Audit:0==0}` {
		t.Errorf("missing native audit: %s, %v", src, err)
	}
	var source bytes.Buffer
	if err := f.WriteRegression(&source, "demo", "TestFound", "newPlan"); err != nil {
		t.Fatal(err)
	}
	if st, err := Explore(t, setup, regressionOptions(t, source.String())); !st.Replayed || !has[*panicFailure](err) {
		t.Errorf("regression lost the stale fragment: %v", err)
	}
	retry := opts.only(onShrink)
	retry.Schedule = Schedule(f.Reproducer())
	if _, err := Explore(t, setup, retry); !has[*panicFailure](err) {
		t.Errorf("shortening lost the stale fragment: %v", err)
	}
}

// Both the label and a field may look like a position and a frame.
func TestAmbiguousSourceLink(t *testing.T) {
	var pc [1]uintptr
	runtime.Callers(1, pc[:])
	native := sourceSite{"actor ./old.go:7 {PC:2}", pc[0]}
	const label = "actor ./old.go:7 {label}"
	site := Location(label+" ./right.go:23", struct{}{})
	quoted, ok := strings.CutSuffix(site, " ./right.go:23 {}")
	if decoded, err := strconv.Unquote(quoted); !ok || err != nil || decoded != label {
		t.Errorf("lost actor label in %q", site)
	}
	for _, tt := range []struct {
		site string
		want string
	}{
		{native.String(), "artifacts_test.go#L"},
		{site, "right.go#L23"},
		{Location("actor ./old.go:7 {label} ./right.go:23", struct{ PC int }{}), "right.go#L23"},
		{Location("actor ./old.go:7 {PC:2} ./right.go:23", struct{ PC int }{}), "right.go#L23"},
		{Location("actor ./right.go:23", struct{ Path string }{" ./old.go:7 {PC:2}"}), "right.go#L23"},
	} {
		f := Failure{Cause: Violation("bad"), Events: []Event{{Step: 1, Site: tt.site}}}
		page, _ := htmlEvents(t, &f)
		if strings.Contains(page, "./old.go#L") || !strings.Contains(page, "./"+tt.want) {
			t.Errorf("wrong source link in %q, want %q", tt.site, tt.want)
		}
	}
}

func TestHTMLUntrackedCauses(t *testing.T) {
	_, native := Explore(t, func(s *Scenario) {
		s.Go("actor", func(a *Actor) { a.Step("first"); a.Step("second"); a.Fatal("stop") })
	}, Options{})
	plan := chainMachine()
	plan.Site = func(int, int) string { return "step" }
	_, generated := plan.Explore(Options{})
	for _, err := range []error{native, generated} {
		f, ok := errors.AsType[*Failure](err)
		if !ok || len(f.Events) < 2 {
			t.Fatal(err)
		}
		page, events := htmlEvents(t, f)
		if events[1].Causes != nil || !strings.Contains(page, `id="chain" type="checkbox" disabled`) || !strings.Contains(page, "Dependencies were not recorded") {
			t.Errorf("claimed to know the dependencies of %v", events)
		}
	}
	// An explicitly empty set of dependencies is known.
	f := Failure{Events: []Event{{Step: 1, Causes: []int{}}, {Step: 2, Causes: []int{1}}}}
	page, events := htmlEvents(t, &f)
	if events[0].Causes == nil || strings.Contains(page, `id="chain" type="checkbox" disabled`) || strings.Contains(page, "Dependencies were not recorded") {
		t.Error("lost the recorded dependency chain")
	}
}

func TestHTMLByteLabels(t *testing.T) {
	labels := []string{"\xff", "\xfe", "�", `"\xff"`}
	f := Failure{Cause: Violation("bytes"), Graph: &StateGraph{states: 2}}
	for i, label := range labels {
		c := Choice{Label: label}
		f.Events = append(f.Events, Event{Step: i + 1, Choice: c})
		f.Graph.edges = append(f.Graph.edges, stateEdge{from: 0, to: 1, choice: c})
	}
	page, events := htmlEvents(t, &f)
	if !utf8.ValidString(page) {
		t.Error("invalid UTF-8 in report")
	}
	_, src, _ := strings.Cut(page, "const branches=")
	var branches []struct{ Label string }
	if err := json.NewDecoder(strings.NewReader(src)).Decode(&branches); err != nil {
		t.Fatal(err)
	}
	if len(branches) != len(labels) {
		t.Fatal(branches)
	}
	for i, label := range labels {
		want := Choice{Label: strconv.Quote(label)}
		if events[i].Choice != want || branches[i].Label != want.String() {
			t.Errorf("%q: choice %q branch %q", label, events[i].Choice, branches[i].Label)
		}
		if f.Events[i].Choice.Label != label || f.Graph.edges[i].choice.Label != label {
			t.Fatal("modified original label")
		}
	}
}

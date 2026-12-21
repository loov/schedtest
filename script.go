package schedtest

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"golang.org/x/tools/go/ssa"
)

// Script describes a regression path by actor, operation and predicate
// names. The zero value is an empty script.
type Script struct {
	MaxSteps    int      // default 1000
	WeakFair    bool     // require continuously ready actors to run
	FairActions []Action // require each continuously enabled action to run
	commands    []scriptCommand
}

type commandKind uint8

const (
	runActor commandKind = iota
	throughStep
	chooseOption
	advanceClock
	expectState
	untilState
)

type scriptCommand struct {
	kind                 commandKind
	actor, label, option string
	delay                time.Duration
}

// Run executes one actor until it blocks or returns. It must take at
// least one step. Use Choose for a step with multiple alternatives.
func (s *Script) Run(actor string) {
	s.commands = append(s.commands, scriptCommand{kind: runActor, actor: actor})
}

// Through runs actor up to and including the next step with this label.
// The initial actor entry does not count as a step with that label.
func (s *Script) Through(actor, label string) {
	s.commands = append(s.commands, scriptCommand{kind: throughStep, actor: actor, label: label})
}

// Choose runs actor through a ChooseNamed call and selects option.
func (s *Script) Choose(actor, label, option string) {
	s.commands = append(s.commands, scriptCommand{kind: chooseOption, actor: actor, label: label, option: option})
}

// Advance requires the next clock jump to have the given duration.
func (s *Script) Advance(delay time.Duration) {
	s.commands = append(s.commands, scriptCommand{kind: advanceClock, delay: delay})
}

// Predicate names a read-only condition for Script.Expect and Script.Until.
// Register it during setup with a unique name. Ordinary searches and
// native runs do not evaluate it.
func (s *Scenario) Predicate(name string, ok func() bool) {
	if name == "" || ok == nil {
		panic(misuse("schedtest: expected a named predicate"))
	}
	if s.predicates[name] {
		panic(misuse("schedtest: duplicate predicate " + name))
	}
	if s.predicates == nil {
		s.predicates = make(map[string]bool)
	}
	s.predicates[name] = true
}

// Expect checks a named predicate without advancing the schedule.
func (s *Script) Expect(name string) {
	s.commands = append(s.commands, scriptCommand{kind: expectState, label: name})
}

// Until runs actor until the named predicate becomes true. It must be
// false on entry, so the script witnesses the transition.
func (s *Script) Until(actor, name string) {
	s.commands = append(s.commands, scriptCommand{kind: untilState, actor: actor, label: name})
}

// Check runs one prefix on a compiled scenario, checking its transitions,
// terminal state and Eventually condition. Other actors may remain runnable.
// It returns the executed steps for use with Schedule.
func (s Script) Check(t testing.TB, m Machine[ModelState]) []Choice {
	t.Helper()
	path, err := s.execute(m, true)
	reportRun(t, Options{}, Stats{Runs: 1, Steps: len(path), Replayed: *replayFlag != ""}, err)
	if err != nil {
		t.Fatal(err)
	}
	return path
}

// Resolve checks each instruction against the current offers. Group
// members use name[index]. "go" and "timer" select a unique runnable
// child or callback. Qualify by function ("go:read") and optionally
// by live instance ("go:read[1]"). Resolve takes up to MaxSteps steps
// and runs the machine's step checks, such as invariants and
// transitions, after each one. It stops at the first failure and returns
// the steps taken so far. Use Check to also check termination and
// progress.
func (s Script) Resolve(m Machine[ModelState]) ([]Choice, error) {
	return s.execute(m, false)
}

type scriptRun struct {
	opts     Options
	route    []Choice
	mismatch error
	command  int
	m        Machine[ModelState]
	state    ModelState
	path     []Choice
	pending  []ModelState // prefix on which Eventually has not yet held
	missed   bool         // the error is an unmet expectation, not a script mistake
}

// expect marks err as an expectation the scenario did not meet.
func (r *scriptRun) expect(err error) error {
	r.missed = true
	return err
}

func (s Script) execute(m Machine[ModelState], check bool) (path []Choice, err error) {
	if m.model == nil || len(s.commands) == 0 {
		return nil, fmt.Errorf("schedtest: a script needs a compiled scenario and at least one command")
	}
	opts := Options{MaxSteps: s.MaxSteps, WeakFair: s.WeakFair, FairActions: s.FairActions}
	opts.defaults()
	if check {
		if err := m.validateFairness(opts); err != nil {
			return nil, err
		}
	}
	r := scriptRun{m: m, state: m.Initial, opts: opts, path: []Choice{}}
	if check {
		r.route, err = parseSchedule(opts.Schedule)
		if err != nil {
			return nil, err
		}
	}
	err = r.play(s.commands, check)
	if r.mismatch != nil {
		return r.path, r.mismatch
	}
	if err != nil {
		return r.path, r.failure(s, check, sound(err))
	}
	if r.route != nil && len(r.path) != len(r.route) {
		return r.path, r.shortReplay()
	}
	return r.path, nil
}

func (r *scriptRun) play(commands []scriptCommand, check bool) (err error) {
	defer catchPanic(&err)
	if check && r.m.Eventually != nil && !r.m.Eventually(r.state) {
		r.pending = []ModelState{r.state}
	}
	for i, cmd := range commands {
		r.command = i + 1
		if err := r.run(cmd); err != nil {
			return err
		}
	}
	r.command = len(commands) + 1
	if check {
		if _, err := r.m.expand(nil, &r.state); err != nil {
			return err
		}
		for _, response := range r.m.Responses {
			if err := r.m.responseReplay(response, r.path, r.opts); err != nil {
				return fmt.Errorf("%s: %w", response.Name, err)
			}
		}
		if r.pending != nil {
			return r.m.progressEnd(r.path, r.pending, r.opts)
		}
	}
	return nil
}

func (r *scriptRun) run(cmd scriptCommand) error {
	switch cmd.kind {
	case advanceClock:
		c := Choice{Actor: -1, Delay: cmd.delay}
		if cmd.delay <= 0 || r.m.Delay == nil || r.m.Delay(r.state) != cmd.delay {
			return r.expect(unavailable(len(r.path), c))
		}
		return r.step(c)
	case expectState, untilState:
		fn, ok := r.m.model.predicates[cmd.label]
		if !ok {
			return fmt.Errorf("unknown predicate %q", cmd.label)
		}
		holds := r.m.model.holds(r.state, fn)
		if cmd.kind == expectState {
			if !holds {
				return r.expect(fmt.Errorf("expected %q after %d steps", cmd.label, len(r.path)))
			}
			return nil
		}
		if holds {
			return r.expect(fmt.Errorf("%q already true before running %q", cmd.label, cmd.actor))
		}
	}
	actor, err := r.m.model.scriptActor(r.state, cmd.actor)
	if err != nil {
		return err
	}
	for start := len(r.path); ; {
		// Expiring a timer can refill the returning callback's slot
		// in the very same step. A new entry needs a new command.
		label, n := r.m.Offer(r.state, actor)
		if n == 0 || len(r.path) > start && r.m.Unstarted != nil && r.m.Unstarted(r.state, actor) {
			switch {
			case cmd.kind != runActor:
				return r.expect(fmt.Errorf("%q blocked or returned before %q", cmd.actor, cmd.label))
			case len(r.path) == start:
				return r.expect(fmt.Errorf("%q blocked or returned before its first step", cmd.actor))
			}
			return nil
		}
		c := Choice{Actor: actor, Label: label}
		match := label == cmd.label
		if match && cmd.kind == throughStep && r.m.Unstarted != nil {
			match = !r.m.Unstarted(r.state, actor)
		}
		if match && cmd.kind == chooseOption {
			c.Variant, match, err = r.m.model.namedVariant(r.state, actor, cmd.option)
			if err != nil {
				return fmt.Errorf("%s at %q: %w", cmd.actor, label, err)
			}
		}
		if n != 1 && !(cmd.kind == chooseOption && match) {
			return r.expect(fmt.Errorf("%q requires a choice at %q", cmd.actor, label))
		}
		if err := r.step(c); err != nil {
			return err
		}
		switch cmd.kind {
		case throughStep, chooseOption:
			if match {
				return nil
			}
		case untilState:
			if r.m.model.holds(r.state, r.m.model.predicates[cmd.label]) {
				return nil
			}
		}
	}
}

func (r *scriptRun) step(c Choice) error {
	if len(r.path) >= r.opts.MaxSteps {
		return fmt.Errorf("script exceeded %d steps", r.opts.MaxSteps)
	}
	if i := len(r.path); r.route != nil {
		switch {
		case i == len(r.route):
			r.mismatch = fmt.Errorf("schedtest: script needs step %d after replay ended", i+1)
		case !sameStep(c, r.route[i]):
			r.mismatch = fmt.Errorf("schedtest: script step %d is %s, replay requested %s", i+1, Schedule([]Choice{c}), Schedule(r.route[i:i+1]))
		}
		if r.mismatch != nil {
			return r.mismatch
		}
	}
	r.path = append(r.path, c)
	next := r.m.Resume(r.state, c)
	if err := r.m.checkStep(r.state, c, next); err != nil {
		return err
	}
	r.state = next
	if r.pending != nil {
		if r.m.Eventually(next) {
			r.pending = nil
		} else {
			r.pending = append(r.pending, next)
		}
	}
	return nil
}

func sameStep(c, want Choice) bool {
	return c.Actor == want.Actor && c.Variant == want.Variant && c.Delay == want.Delay
}

func (c scriptCommand) String() string {
	switch c.kind {
	case runActor:
		return fmt.Sprintf("Run(%q)", c.actor)
	case throughStep:
		return fmt.Sprintf("Through(%q, %q)", c.actor, c.label)
	case chooseOption:
		return fmt.Sprintf("Choose(%q, %q, %q)", c.actor, c.label, c.option)
	case advanceClock:
		return fmt.Sprintf("Advance(%s)", c.delay)
	case expectState:
		return fmt.Sprintf("Expect(%q)", c.label)
	case untilState:
		return fmt.Sprintf("Until(%q, %q)", c.actor, c.label)
	}
	panic("unknown script command")
}

func (r *scriptRun) shortReplay() error {
	return fmt.Errorf("schedtest: script executed %d of %d replay steps", len(r.path), len(r.route))
}

// Keep the machine error intact for native replay and failure comparison.
// A command is part of the diagnostic, not part of the machine's error.
type scriptFailure struct {
	commands                    []scriptCommand
	context                     string
	check, weakFair, customFair bool
	maxSteps                    int
	// missed reports an unmet expectation, such as a predicate that does
	// not hold, rather than an unknown name or an exceeded step limit.
	missed bool
}

func (r *scriptRun) failure(s Script, check bool, err error) *Failure {
	commands := s.commands
	context := "script completion"
	switch {
	case r.command == 0:
		commands = nil
		context = "script initial state"
	case r.command <= len(commands):
		commands = commands[:r.command]
		context = fmt.Sprintf("script command %d %s", r.command, commands[r.command-1])
	}
	if r.route != nil && len(r.path) < len(r.route) {
		context += fmt.Sprintf(" (%v)", r.shortReplay())
	}
	f := &Failure{Run: 1, Path: r.path, Cause: err, script: &scriptFailure{
		commands: append([]scriptCommand(nil), s.commands...), context: context,
		check: check, weakFair: s.WeakFair, customFair: len(s.FairActions) > 0, maxSteps: r.opts.MaxSteps,
		missed: r.missed,
	}}
	if check {
		f.weakFair, f.customFair = s.WeakFair, len(s.FairActions) > 0
	}
	// Diagnose the steps that ran, then let Reproducer return the
	// requested replay so the report repeats what the user asked for.
	r.m.diagnose(f, false)
	f.requested = r.route
	var history strings.Builder
	if n := len(r.path); n != 0 {
		fmt.Fprintf(&history, "\nlast step: %d. %s", n, r.path[n-1])
	}
	if len(commands) > 0 {
		history.WriteString("\nscript:")
	}
	for i, c := range commands {
		fmt.Fprintf(&history, "\n  %d. %s", i+1, c)
	}
	f.Details = history.String() + f.Details
	return f
}

func (p *program) holds(state ModelState, fn int64) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.view(state).evaluate(fn) != 0
}

// Read the names from the suspended call. They are already part of the
// snapshot, so ordinary exploration needs no extra state for scripts.
func (p *program) namedVariant(state ModelState, id int, name string) (int, bool, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	s := p.view(state)
	suspended := &s.actors[id]
	if !suspended.started || suspended.variants == delivered {
		return 0, false, nil
	}
	f := suspended.top()
	if f.ops[f.pc].call != "schedtest.Actor.ChooseNamed" {
		return 0, false, nil
	}
	t := suspended.clone()
	f = t.top()
	v := Executor{image: s, t: &t}
	base, n, _, _ := v.slice(f.code[f.pc].(*ssa.Call).Call.Args[2])
	found := -1
	for i := range n {
		if p.text[v.Load(base+i)] == name {
			if found >= 0 {
				return 0, true, fmt.Errorf("ambiguous choice %q", name)
			}
			found = int(i)
		}
	}
	if found < 0 {
		return 0, true, fmt.Errorf("unknown choice %q", name)
	}
	return found, true, nil
}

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

// Predicate names a read-only condition for Script.Expect, Script.Until
// and LookupPredicate.
// Register it during setup with a unique name. Ordinary searches and
// native runs do not evaluate it.
func (s *Scenario) Predicate(name string, ok func() bool) {
	s.requireSetup("Predicate")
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

// LookupPredicate returns the condition registered by Scenario.Predicate
// or Scenario.Cover and whether it exists. Call the condition only with
// states from m. It reads the saved state without advancing the schedule.
func LookupPredicate(m Machine[ModelState], name string) (func(ModelState) bool, bool) {
	if p := m.model; p != nil {
		if fn, ok := p.predicates[name]; ok {
			return func(state ModelState) bool { return p.holds(state, fn) }, true
		}
	} else if b := m.execution.script(); b != nil {
		if test, ok := b.predicates[name]; ok {
			return test, true
		}
	}
	return nil, false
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
	reportRun(t, m.scheduling(), Options{}, Stats{Runs: 1, Steps: len(path), Replayed: flagSchedule() != ""}, err)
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

type compiledScript[S comparable] struct {
	labels     []string
	options    func(S, int) []string
	predicates map[string]func(S) bool
}

func (m *Machine[S]) bindPredicate(name string, holds func(S) bool, cover bool) {
	if b := m.execution.script(); b != nil {
		if b.predicates == nil {
			b.predicates = make(map[string]func(S) bool)
		}
		b.predicates[name] = holds
	}
	if cover {
		m.goals = append(m.goals, goal[S]{name, holds})
	}
}

type scriptRun struct {
	*replay[ModelState]
	maxSteps  int
	route     []Choice
	mismatch  error
	command   int
	predicate bool // still evaluating a predicate when the script failed
	missed    bool // the error is an unmet expectation, not a script mistake
}

// expect marks err as an expectation the scenario did not meet.
func (r *scriptRun) expect(err error) error {
	r.missed = true
	return err
}

func (s Script) execute(m Machine[ModelState], check bool) (path []Choice, err error) {
	bindings := m.execution.script()
	if len(s.commands) == 0 || m.model == nil && (bindings == nil || bindings.labels == nil) {
		return nil, fmt.Errorf("schedtest: a script needs a compiled scenario and at least one command")
	}
	opts := Options{MaxSteps: s.MaxSteps, WeakFair: s.WeakFair, FairActions: s.FairActions}
	if check {
		if err := opts.defaults(m.scheduling()); err != nil {
			return nil, err
		}
	} else if opts.MaxSteps == 0 {
		opts.MaxSteps = defaultMaxSteps
	}
	if err := opts.validate(); err != nil {
		return nil, err
	}
	if check {
		if err := m.validateFairness(opts); err != nil {
			return nil, err
		}
	}
	r := scriptRun{maxSteps: opts.MaxSteps}
	opts.MaxSteps = 0 // a script may stop at the limit
	m.goals = nil
	if !check {
		m.Eventually, m.Responses = nil, nil
	}
	r.replay = m.newReplay(opts)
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
	if err := r.start(); err != nil {
		return err
	}
	for i, cmd := range commands {
		r.command = i + 1
		if err := r.run(cmd); err != nil {
			return err
		}
	}
	r.command = len(commands) + 1
	if check {
		return r.end()
	}
	return nil
}

func (r *scriptRun) run(cmd scriptCommand) error {
	var test func(ModelState) bool
	switch cmd.kind {
	case advanceClock:
		c := Choice{Actor: -1, Delay: cmd.delay}
		if cmd.delay <= 0 {
			return fmt.Errorf("Advance requires a positive duration")
		}
		if r.m.Delay == nil || r.m.Delay(r.state) != cmd.delay {
			return r.expect(unavailable(len(r.path), c))
		}
		return r.step(c)
	case expectState, untilState:
		var ok bool
		test, ok = LookupPredicate(r.m, cmd.label)
		if !ok {
			return fmt.Errorf("unknown predicate %q", cmd.label)
		}
		holds := r.holds(test)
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
	actor, err := r.scriptActor(cmd.actor)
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
			match = false
			if r.m.model != nil {
				c.Variant, match, err = r.m.model.namedVariant(r.state, actor, cmd.option)
			} else if options := r.m.execution.script().options; options != nil {
				if names := options(r.state, actor); names != nil {
					match = true
					c.Variant, err = choiceIndex(cmd.option, int64(len(names)), func(i int64) string { return names[i] })
				}
			}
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
			if r.holds(test) {
				return nil
			}
		}
	}
}

func (r *scriptRun) step(c Choice) error {
	if len(r.path) >= r.maxSteps {
		return fmt.Errorf("script exceeded %d steps", r.maxSteps)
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
	return r.replay.step(c)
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
	missed    bool
	predicate bool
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
	f := &Failure{Run: 1, Path: r.path, Cause: err, requested: r.route, script: &scriptFailure{
		commands: append([]scriptCommand(nil), s.commands...), context: context,
		check: check, weakFair: s.WeakFair, customFair: len(s.FairActions) > 0, maxSteps: r.maxSteps,
		missed: r.missed, predicate: r.predicate,
	}}
	if check {
		f.weakFair, f.customFair = s.WeakFair, len(s.FairActions) > 0
	}
	r.m.diagnose(f, r.opts, false)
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

// Leave predicate set on panic. A schedule alone never calls it.
func (r *scriptRun) holds(test func(ModelState) bool) bool {
	r.predicate = true
	ok := test(r.state)
	r.predicate = false
	return ok
}

func (p *modelExecution) holds(state ModelState, fn int64) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.view(state).evaluate(fn) != 0
}

// Read the names from the suspended call. They are already part of the
// snapshot, so ordinary exploration needs no extra state for scripts.
func (p *modelExecution) namedVariant(state ModelState, id int, name string) (int, bool, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	s := p.view(state)
	suspended := &s.actors[id]
	if !suspended.started || suspended.variants == delivered {
		return 0, false, nil
	}
	f := suspended.top()
	if !f.ops[f.pc].op.is("schedtest.Actor.ChooseNamed") {
		return 0, false, nil
	}
	t := suspended.clone()
	f = t.top()
	v := Executor{image: s, t: &t}
	base, n, _, _ := v.slice(f.code[f.pc].(*ssa.Call).Call.Args[2])
	index, err := choiceIndex(name, n, func(i int64) string { return p.text[v.Load(base+i)] })
	return index, true, err
}

func choiceIndex(name string, n int64, at func(int64) string) (int, error) {
	found := -1
	for i := range n {
		if at(i) == name {
			if found >= 0 {
				return 0, fmt.Errorf("ambiguous choice %q", name)
			}
			found = int(i)
		}
	}
	if found < 0 {
		return 0, fmt.Errorf("unknown choice %q", name)
	}
	return found, nil
}

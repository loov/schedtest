package schedtest

import (
	"fmt"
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
// Register it during setup. Ordinary searches and native runs ignore it.
func (s *Scenario) Predicate(name string, ok func() bool) {}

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
	if err != nil {
		t.Fatal(err)
	}
	return path
}

// Resolve checks each instruction against the current offers. Group
// members use name[index]. "go" and "timer" select a unique runnable
// child or callback. Resolve checks transitions for up to MaxSteps steps.
// Use Check to also check termination and progress.
func (s Script) Resolve(m Machine[ModelState]) ([]Choice, error) {
	return s.execute(m, false)
}

type scriptRun struct {
	opts    Options
	m       Machine[ModelState]
	state   ModelState
	path    []Choice
	pending []ModelState // prefix on which Eventually has not yet held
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
	defer catchPanic(&err)
	defer func() { path = r.path }()
	if check && m.Eventually != nil && !m.Eventually(m.Initial) {
		r.pending = []ModelState{m.Initial}
	}
	for i, cmd := range s.commands {
		if err := r.run(cmd); err != nil {
			return r.path, fmt.Errorf("script command %d: %w", i+1, err)
		}
	}
	if check {
		if err := m.checkTerminal(r.state, nil); err != nil {
			return r.path, r.failure(err)
		}
		if r.pending != nil {
			if err := m.progressEnd(r.path, r.pending, opts); err != nil {
				return r.path, r.failure(err)
			}
		}
	}
	return r.path, nil
}

func (r *scriptRun) run(cmd scriptCommand) error {
	switch cmd.kind {
	case advanceClock:
		c := Choice{Actor: -1, Delay: cmd.delay}
		if cmd.delay <= 0 || r.m.Delay == nil || r.m.Delay(r.state) != cmd.delay {
			return unavailable(len(r.path), c)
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
				return fmt.Errorf("expected %q after %d steps", cmd.label, len(r.path))
			}
			return nil
		}
		if holds {
			return fmt.Errorf("%q already true before running %q", cmd.label, cmd.actor)
		}
	}
	actor, err := r.m.model.scriptActor(r.m, r.state, cmd.actor)
	if err != nil {
		return err
	}
	for start := len(r.path); ; {
		label, n := r.m.Offer(r.state, actor)
		if n == 0 {
			if cmd.kind == runActor && len(r.path) > start {
				return nil
			}
			return fmt.Errorf("%q blocked or returned before %q", cmd.actor, cmd.label)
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
			return fmt.Errorf("%q requires a choice at %q", cmd.actor, label)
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
	r.path = append(r.path, c)
	next := r.m.Resume(r.state, c)
	if err := r.m.checkStep(r.state, c, next); err != nil {
		return r.failure(err)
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

func (r *scriptRun) failure(err error) error {
	f := &Failure{Run: 1, Path: r.path, Cause: err}
	r.m.diagnose(f, false)
	return f
}

func (p *program) holds(state ModelState, fn int64) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.view(state).evaluate(fn) != 0
}

func (p *program) scriptActor(m Machine[ModelState], state ModelState, name string) (int, error) {
	id := -1
	for i := range m.Actors {
		if i < len(p.entryLabels) {
			if p.entryLabels[i] != name {
				continue
			}
		} else {
			kind := "go"
			if i >= len(p.entryLabels)+p.children {
				kind = "timer"
			}
			if kind != name {
				continue
			}
			if _, n := m.Offer(state, i); n == 0 {
				continue
			}
		}
		if id != -1 {
			return -1, fmt.Errorf("ambiguous actor %q", name)
		}
		id = i
	}
	if id < 0 {
		return -1, fmt.Errorf("unknown or unavailable actor %q", name)
	}
	return id, nil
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

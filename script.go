package schedtest

import (
	"fmt"
	"time"

	"golang.org/x/tools/go/ssa"
)

// Script describes a regression path by actor and operation names.
// The zero value is an empty script. Resolve it against a compiled
// scenario to obtain a path for Schedule.
type Script struct{ commands []scriptCommand }

type scriptCommand struct {
	actor, label, option string
	delay                time.Duration
	clock, choose, run   bool
}

// Run executes one actor until it blocks or returns. It must take at
// least one step. Use Choose for a step with multiple alternatives.
func (s *Script) Run(actor string) {
	s.commands = append(s.commands, scriptCommand{actor: actor, run: true})
}

// Through runs actor up to and including the next step with this label.
func (s *Script) Through(actor, label string) {
	s.commands = append(s.commands, scriptCommand{actor: actor, label: label})
}

// Choose runs actor through a ChooseNamed call and selects option.
func (s *Script) Choose(actor, label, option string) {
	s.commands = append(s.commands, scriptCommand{actor: actor, label: label, option: option, choose: true})
}

// Advance requires the next clock jump to have the given duration.
func (s *Script) Advance(delay time.Duration) {
	s.commands = append(s.commands, scriptCommand{clock: true, delay: delay})
}

// Resolve checks each instruction against the current offers. Group
// members use name[index]. "go" and "timer" select a unique runnable
// child or callback. Resolve checks transitions for up to 1000 steps.
// Pass the resolved path to Search to run terminal and progress checks.
func (s Script) Resolve(m Machine[ModelState]) (path []Choice, err error) {
	if m.model == nil || len(s.commands) == 0 {
		return nil, fmt.Errorf("schedtest: a script needs a compiled scenario and at least one command")
	}
	defer catchPanic(&err)
	state := m.Initial
	for i, cmd := range s.commands {
		actor := -1
		if !cmd.clock {
			actor, err = m.model.scriptActor(m, state, cmd.actor)
			if err != nil {
				return path, fmt.Errorf("script command %d: %w", i+1, err)
			}
		}
		for start := len(path); ; {
			if len(path) >= defaultMaxSteps {
				return path, fmt.Errorf("script exceeded %d steps", defaultMaxSteps)
			}
			c := Choice{Actor: actor, Delay: cmd.delay}
			if cmd.clock {
				if cmd.delay <= 0 || m.Delay == nil || m.Delay(state) != cmd.delay {
					return path, unavailable(len(path), c)
				}
			} else {
				label, n := m.Offer(state, actor)
				if n == 0 {
					if cmd.run && len(path) > start {
						break
					}
					return path, fmt.Errorf("script command %d: %q blocked or returned before %q", i+1, cmd.actor, cmd.label)
				}
				c.Label = label
				if cmd.choose && label == cmd.label {
					c.Variant, err = m.model.namedVariant(state, actor, cmd.option)
					if err != nil {
						return path, fmt.Errorf("%s at %q: %w", cmd.actor, label, err)
					}
				} else if n != 1 {
					return path, fmt.Errorf("script command %d: %q requires a choice at %q", i+1, cmd.actor, label)
				}
			}
			path = append(path, c)
			next := m.Resume(state, c)
			if err := m.checkStep(state, c, next); err != nil {
				f := &Failure{Run: 1, Path: path, Cause: err}
				m.diagnose(f, false)
				return path, f
			}
			state = next
			if cmd.clock || !cmd.run && c.Label == cmd.label {
				break
			}
		}
	}
	return path, nil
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
func (p *program) namedVariant(state ModelState, id int, name string) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	s := p.view(state)
	t := s.actors[id].clone()
	f := t.top()
	if !t.started || f.ops[f.pc].call != "schedtest.Actor.ChooseNamed" {
		return 0, fmt.Errorf("expected ChooseNamed")
	}
	v := Executor{image: s, t: &t}
	base, n, _, _ := v.slice(f.code[f.pc].(*ssa.Call).Call.Args[2])
	found := -1
	for i := range n {
		if p.text[v.Load(base+i)] == name {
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

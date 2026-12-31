package schedtest

import (
	"testing"
	"time"

	"github.com/loov/schedtest/internal/search"
)

// Script describes a regression path by actor, operation and predicate
// names. The zero value is an empty script. You can copy a prefix and
// add commands independently to each copy. Copies share the FairActions
// slice until you replace or clone it.
type Script struct {
	MaxSteps    int      // default 1000
	WeakFair    bool     // require continuously ready actors to run
	FairActions []Action // require each continuously enabled action to run
	commands    search.Commands
}

// Run executes one actor until it blocks or returns. It must take at
// least one step. Use Choose for a step with multiple alternatives.
func (s *Script) Run(actor string) { s.commands.Run(actor) }

// Through runs actor up to and including the next step with this label.
// The initial actor entry does not count as a step with that label.
func (s *Script) Through(actor, label string) { s.commands.Through(actor, label) }

// Choose runs actor through a ChooseNamed call and selects option.
func (s *Script) Choose(actor, label, option string) { s.commands.Choose(actor, label, option) }

// Advance requires the next clock jump to have the given duration.
func (s *Script) Advance(delay time.Duration) { s.commands.Advance(delay) }

// Expect checks a named predicate without advancing the schedule.
func (s *Script) Expect(name string) { s.commands.Expect(name) }

// Until runs actor until the named predicate becomes true. It must be
// false on entry, so the script witnesses the transition.
func (s *Script) Until(actor, name string) { s.commands.Until(actor, name) }

// Check runs one prefix on a compiled scenario, checking its transitions,
// terminal state, eventual conditions and recurring responses. Other actors
// may remain runnable.
// It returns the executed steps for use with Schedule.
func (s Script) Check(t testing.TB, m Compiled) []Choice {
	t.Helper()
	return s.commands.Check(t, modelMachine(m), s.options())
}

// Resolve checks each instruction against the current offers. Group
// members use name[index]. "go" and "timer" select a unique runnable
// child or callback. Qualify by function ("go:read") and optionally
// by live instance ("go:read[1]"). Resolve takes up to MaxSteps steps
// and runs the machine's step checks, such as invariants and
// transitions, after each one. It stops at the first failure and returns
// the steps taken so far. Use Check to also check termination and
// progress.
func (s Script) Resolve(m Compiled) ([]Choice, error) { return s.Execute(m, false) }

// Execute resolves the script and optionally checks termination and progress.
func (s Script) Execute(m Compiled, check bool) ([]Choice, error) {
	return s.commands.Execute(modelMachine(m), s.options(), check)
}

func (s Script) options() Options {
	return Options{MaxSteps: s.MaxSteps, WeakFair: s.WeakFair, FairActions: s.FairActions}
}

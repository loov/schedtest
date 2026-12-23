//go:build crosscheck

package schedtest

import "testing"

type hiddenInput int

func (hiddenInput) GoString() string { return "input" }

func TestCrosscheckInputs(t *testing.T) {
	setup := func(s *Scenario, x *hiddenInput) { s.Go("read", func(*Actor) { _ = *x }) }
	count := func() int { n := 0; crossSeen.Range(func(any, any) bool { n++; return true }); return n }
	x := new(hiddenInput)
	*x = hiddenInput(count())
	if _, err := CompileCase(x, setup); err != nil {
		t.Fatal(err)
	}
	before := count()
	(*x)++
	if _, err := CompileCase(x, setup); err != nil {
		t.Fatal(err)
	}
	if count() != before+1 {
		t.Fatal("two inputs shared one crosscheck")
	}
}

func crossMachine() Machine[ModelState] {
	return Machine[ModelState]{Actors: 1,
		Offer: func(s ModelState, i int) (string, int) {
			if s == 0 {
				return "go", 1
			}
			return "", 0
		},
		Resume: func(s ModelState, c Choice) ModelState { return 1 },
	}
}

func TestCrosscheckReplay(t *testing.T) {
	prev := *replayFlag
	defer func() { *replayFlag = prev }()
	*replayFlag = "0"
	if fail, complete, wrong := compareModes(crossMachine()); fail != nil || !complete || len(wrong) != 0 {
		t.Fatal(fail, complete, wrong)
	}
}

func TestCrosscheckReductions(t *testing.T) {
	m := crossMachine()
	// Keep the exhaustive Verify pass from independently calling Canonical on the initial state.
	m.Offer = func(s ModelState, i int) (string, int) {
		if s == 0 {
			return "go", crossVerify + 1
		}
		return "", 0
	}
	entry, dpor := false, false
	m.entry = func(Machine[ModelState]) ([]Choice, func(ModelState) bool) { entry = true; return nil, nil }
	m.Canonical = func(s ModelState) ModelState {
		if s == 0 {
			dpor = true
		}
		return s
	}
	m.Access = func(ModelState, int) Access { return Access{Unknown: true} }
	if fail, complete, wrong := compareModes(m); fail != nil || !complete || len(wrong) != 0 || !entry || !dpor {
		t.Error(fail, complete, wrong, entry, dpor)
	}
}

func TestCrosscheckFailures(t *testing.T) {
	m := crossMachine()
	m.Terminal = func(ModelState) error { return Violation("bug") }
	m.Access = func(ModelState, int) Access { panic("broken reduction") }
	if _, _, wrong := compareModes(m); len(wrong) == 0 {
		t.Error("accepted a reduction panic instead of a terminal violation")
	}
}

package search

import (
	"fmt"
	"strconv"
	"strings"
)

// ActorID returns the scheduler slot of a unique named actor in a
// compiled scenario. Group members use name[index]. Unlike Actor.Index,
// the slot counts goroutines started during setup. Dynamic actors have
// no fixed slot.
func (m Machine[S]) ActorID(name string) (int, error) {
	id, err := m.registeredActor(name)
	if err == nil && id < 0 {
		err = fmt.Errorf("unknown actor %q", name)
	}
	return id, err
}

func (m *Machine[S]) registeredActor(name string) (int, error) {
	var labels []string
	var children map[int]bool
	if p := m.bind.Managed; p != nil {
		labels, children = p.Labels()
	} else if b := m.bind.Execution.script(); b != nil && b.labels != nil {
		labels = b.labels
	} else {
		return -1, fmt.Errorf("schedtest: actor lookup requires a compiled scenario")
	}
	id := -1
	for i, label := range labels {
		if label != name || children[i] {
			continue
		}
		if id >= 0 {
			return -1, fmt.Errorf("ambiguous actor %q", name)
		}
		id = i
	}
	return id, nil
}

type ActorSelector struct {
	Kind, Function string
	Index          int
	Indexed        bool
}

// parseSelector recognizes go, timer and their qualified forms.
// Other strings are ordinary registered names, including group members.
func parseSelector(name string) (ActorSelector, error) {
	kind, fn, qualified := strings.Cut(name, ":")
	if kind != "go" && kind != "timer" {
		return ActorSelector{}, nil
	}
	a := ActorSelector{Kind: kind, Function: fn}
	if !qualified {
		return a, nil
	}
	if base, index, ok := strings.Cut(fn, "["); ok {
		digits, closed := strings.CutSuffix(index, "]")
		n, err := strconv.Atoi(digits)
		if !closed || err != nil || n < 0 {
			return a, fmt.Errorf("invalid actor index in %q", name)
		}
		a.Function, a.Index, a.Indexed = base, n, true
	}
	if a.Function == "" {
		return a, fmt.Errorf("missing function in %q", name)
	}
	return a, nil
}

func (r *scriptRun) scriptActor(name string) (int, error) {
	p := r.m.bind.Managed
	id, err := r.m.registeredActor(name)
	if err != nil {
		return -1, err
	}
	a, err := parseSelector(name)
	if err != nil && id < 0 {
		return -1, err
	}
	if p != nil && err == nil && a.Kind != "" {
		child, dispatch, err := p.SelectChild(r.state, a)
		if err != nil || (child >= 0 || dispatch != nil) && id >= 0 {
			return -1, fmt.Errorf("ambiguous actor %q", name)
		}
		if dispatch != nil {
			if err := r.step(*dispatch); err != nil {
				return -1, err
			}
		}
		if child >= 0 {
			return child, nil
		}
	}
	if id < 0 {
		return -1, fmt.Errorf("unknown or unavailable actor %q", name)
	}
	return id, nil
}

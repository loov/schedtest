package schedtest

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
	if m.model == nil {
		return -1, fmt.Errorf("schedtest: actor lookup requires a compiled scenario")
	}
	id, err := m.model.registeredActor(name)
	if err == nil && id < 0 {
		err = fmt.Errorf("unknown actor %q", name)
	}
	return id, err
}

func (p *program) registeredActor(name string) (int, error) {
	id := -1
	for i, label := range p.entryLabels {
		if label != name || p.setupChildren[i] {
			continue
		}
		if id >= 0 {
			return -1, fmt.Errorf("ambiguous actor %q", name)
		}
		id = i
	}
	return id, nil
}

type actorSelector struct {
	kind, function string
	index          int
	indexed        bool
}

// parseSelector recognizes go, timer and their qualified forms.
// Other strings are ordinary registered names, including group members.
func parseSelector(name string) (actorSelector, error) {
	kind, fn, qualified := strings.Cut(name, ":")
	if kind != "go" && kind != "timer" {
		return actorSelector{}, nil
	}
	a := actorSelector{kind: kind, function: fn}
	if !qualified {
		return a, nil
	}
	if base, index, ok := strings.Cut(fn, "["); ok {
		digits, closed := strings.CutSuffix(index, "]")
		n, err := strconv.Atoi(digits)
		if !closed || err != nil || n < 0 {
			return a, fmt.Errorf("invalid actor index in %q", name)
		}
		a.function, a.index, a.indexed = base, n, true
	}
	if a.function == "" {
		return a, fmt.Errorf("missing function in %q", name)
	}
	return a, nil
}

func (t *thread) rootName() string {
	if len(t.frames) == 0 || t.builtin {
		return ""
	}
	// Method values and expressions have different SSA wrappers. Instantiated functions
	// carry type arguments in their SSA name.
	name := strings.TrimSuffix(t.frames[0].fn.Name(), "$bound")
	name = strings.TrimSuffix(name, "$thunk")
	base, _, _ := strings.Cut(name, "[")
	return base
}

func (p *program) scriptActor(state ModelState, name string) (int, error) {
	id, err := p.registeredActor(name)
	if err != nil {
		return -1, err
	}
	a, err := parseSelector(name)
	if err != nil && id < 0 {
		return -1, err
	}
	if err == nil && a.kind != "" {
		child, err := p.selectChild(state, a)
		if err != nil || child >= 0 && id >= 0 {
			return -1, fmt.Errorf("ambiguous actor %q", name)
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

func (p *program) selectChild(state ModelState, a actorSelector) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	s := p.view(state)
	first, last := 0, len(p.entryLabels)+p.children
	if a.kind == "timer" {
		first, last = last, min(last+callbackSlots, len(s.actors))
	}
	id := -1
	for i := first; i < last; i++ {
		if i < len(p.entryLabels) && !p.setupChildren[i] {
			continue
		}
		t := &s.actors[i]
		if a.function != "" && t.rootName() != a.function {
			continue
		}
		// Count blocked instances so a wait cannot redirect an indexed
		// command to a peer. The caller checks readiness before running.
		if a.indexed {
			if a.index == 0 {
				return i, nil
			}
			a.index--
			continue
		}
		if _, n := s.offer(i); n == 0 {
			continue
		}
		if id >= 0 {
			return -1, fmt.Errorf("multiple runnable children")
		}
		id = i
	}
	return id, nil
}

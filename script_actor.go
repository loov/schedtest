package schedtest

import (
	"fmt"
	"strings"

	"github.com/loov/schedtest/internal/search"
)

func (t *thread) rootName() string {
	if len(t.frames) == 0 || t.builtin {
		return ""
	}
	return scriptName(t.frames[0].function)
}

func scriptName(fn *function) string {
	// Method values and expressions have different SSA wrappers. Instantiated functions
	// carry type arguments in their SSA name.
	name := strings.TrimSuffix(fn.fn.Name(), "$bound")
	name = strings.TrimSuffix(name, "$thunk")
	base, _, _ := strings.Cut(name, "[")
	return base
}

func (p *modelExecution) SelectChild(state ModelState, a search.ActorSelector) (int, *Choice, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	s := p.view(state)
	first, last := 0, len(p.entryLabels)+p.children
	if a.Kind == "timer" {
		first, last = last, min(last+callbackSlots, len(s.actors))
	}
	id := -1
	for i := first; i < last; i++ {
		if i < len(p.entryLabels) && !p.setupChildren[i] {
			continue
		}
		t := &s.actors[i]
		if a.Function != "" && t.rootName() != a.Function {
			continue
		}
		// Count blocked instances so a wait cannot redirect an indexed
		// command to a peer. The caller checks readiness before running.
		if a.Indexed {
			if a.Index == 0 {
				return i, nil, nil
			}
			a.Index--
			continue
		}
		if _, n := s.offer(i); n == 0 {
			continue
		}
		if id >= 0 {
			return -1, nil, fmt.Errorf("multiple runnable children")
		}
		id = i
	}
	// An immediate callback can still be waiting for dispatch when
	// Stop or Reset can observe it. Include it in the same selection
	// as running callbacks and record its dispatch in the replay.
	var dispatch *Choice
	if a.Kind == "timer" && s.dispatchTimers {
		label, _ := s.clockWork(last)
		variant := -1
		for tm := range s.pendingCallbacks {
			variant++
			if a.Function != "" && (tm.callback == nilFunc || scriptName(&s.list[s.values[tm.callback][0]]) != a.Function) {
				continue
			}
			if a.Indexed && a.Index != 0 {
				a.Index--
				continue
			}
			if id >= 0 || dispatch != nil {
				return -1, nil, fmt.Errorf("multiple runnable callbacks")
			}
			dispatch = &Choice{Actor: last, Label: label, Variant: variant}
			id = s.freeCallback()
			if a.Indexed {
				break
			}
		}
	}
	return id, dispatch, nil
}

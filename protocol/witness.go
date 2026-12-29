package protocol

import (
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"slices"
)

// Encode stores offer indices for replay on the same model and configuration.
// It panics if a step has a negative index, which no search produces.
func Encode(path []Step) string {
	var buf []byte
	for i, p := range path {
		if p.Index < 0 {
			panic(fmt.Sprintf("protocol: step %d has a negative index: %v", i, p))
		}
		buf = binary.AppendUvarint(buf, uint64(p.Index))
	}
	return base64.RawURLEncoding.EncodeToString(buf)
}

// Decode reconstructs action names from the model's current offer order.
func (m Model[S]) Decode(code string) ([]Step, error) {
	if m.Next == nil {
		return nil, fmt.Errorf("protocol: missing Next")
	}
	buf, err := base64.RawURLEncoding.DecodeString(code)
	if err != nil {
		return nil, err
	}
	var path []Step
	s := m.Initial
	var out Steps[S]
	for len(buf) > 0 {
		i, n := binary.Uvarint(buf)
		if n <= 0 {
			return nil, fmt.Errorf("protocol: invalid offer at step %d", len(path))
		}
		out.edges = out.edges[:0]
		out.required = false
		m.Next(s, &out)
		if i >= uint64(len(out.edges)) {
			return nil, fmt.Errorf("protocol: invalid offer at step %d", len(path))
		}
		e := out.edges[i]
		path = append(path, Step{e.action, int(i)})
		s = e.state
		buf = buf[n:]
	}
	return path, nil
}

// Witness checks that the path ends in the named invariant violation,
// deadlock or fair stutter with an outstanding response.
func (m Model[S]) Witness(path []Step, name string) bool {
	var out Steps[S]
	return m.validate(63) == nil && m.witness(path, name, m.response(name), &out, false)
}

// Response names are unique in a validated model.
func (m Model[S]) response(name string) *Response[S] {
	for i := range m.Progress {
		if m.Progress[i].Name == name {
			return &m.Progress[i]
		}
	}
	return nil
}

// Removing steps can move a later offer to a different position. Only
// repair private candidates, never a path supplied for strict replay.
func (m Model[S]) witness(path []Step, name string, p *Response[S], out *Steps[S], repair bool) bool {
	s := m.Initial
	pending := false
	for depth := 0; ; depth++ {
		if m.Check != nil {
			if got := m.Check(s); got != "" {
				return depth == len(path) && got == name && !m.reserved(got)
			}
		}
		if p != nil {
			if p.When == nil && depth == 0 || p.When != nil && p.When(s) {
				pending = true
			}
			if p.Then(s) {
				pending = false
			}
		}
		out.edges = out.edges[:0]
		out.required = false
		m.Next(s, out)
		if depth == len(path) {
			if len(out.edges) == 0 && m.Terminal != nil && !m.Terminal(s) {
				return name == deadlockName
			}
			return !out.required && pending
		}
		p := &path[depth]
		if repair && (p.Index >= len(out.edges) || out.edges[p.Index].action != p.Action) {
			p.Index = slices.IndexFunc(out.edges, func(e edge[S]) bool { return e.action == p.Action })
		}
		if p.Index < 0 || p.Index >= len(out.edges) || out.edges[p.Index].action != p.Action {
			return false
		}
		s = out.edges[p.Index].state
	}
}

// Shorten removes contiguous runs of steps while preserving the violation.
// It returns the original path if the failure is not a replayable witness.
func (m Model[S]) Shorten(path []Step, name string) []Step {
	var out Steps[S]
	p := m.response(name)
	if m.validate(63) != nil || !m.witness(path, name, p, &out, false) {
		return path
	}
	// Index repair can change any later offer. Keep the candidate separate
	// from both the caller's path and the last accepted witness.
	scratch := make([]Step, len(path))
	var shorter []Step
	for size := len(path); size > 0; size /= 2 {
		for i := 0; i+size <= len(path); {
			candidate := append(scratch[:0], path[:i]...)
			candidate = append(candidate, path[i+size:]...)
			if m.witness(candidate, name, p, &out, true) {
				shorter = append(shorter[:0], candidate...)
				path = shorter
				continue
			}
			// Moving the cut one place replaces just one step. Compare the
			// original steps because the rejected candidate may be repaired.
			for i+size < len(path) && path[i] == path[i+size] {
				i++
			}
			i++
		}
	}
	return path
}

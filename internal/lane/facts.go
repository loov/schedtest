// Package lane tracks what an actor can learn about worker identities
// and lane positions when a model analysis follows its SSA instructions.
package lane

import (
	"encoding/binary"
	"slices"

	"golang.org/x/tools/go/ssa"
)

// Facts interns the values of one scan. Reuse it across passes, since
// later passes compare facts by identity and refine earlier choices.
type Facts struct {
	Clean     *Fact
	facts     map[factKey]*Fact
	choices   []bool
	choiceIDs map[*ssa.Call]int
}

// NewFacts starts a scan. Choice zero means no choice supplied the value.
func NewFacts() *Facts {
	c := &Facts{facts: map[factKey]*Fact{}, choices: []bool{false}, choiceIDs: map[*ssa.Call]int{}}
	c.Clean = c.Intern(Fact{})
	return c
}

// Fact records what the scan knows about a value. A fact returned by
// Intern and its slices are immutable. Copy the fact before refining it.
type Fact struct {
	// Values holds the value in each scanned actor: an address, a slice header
	// or a closure that setup fixed, a constant, or a number computed from
	// the actor's own index.
	Values []int64
	Index  bool // computed from the actor's own index
	Leads  bool // the address of a variable that holds an actor's index
	Null   bool // the nil constant
	Empty  bool // that constant for a slice, which has a length
	Maybe  bool // the value can be nil instead of what the rest tells
	// Object is what the value points to if the scanned code allocated it,
	// and Offset the word in it, or -1 for an unknown one.
	Object *Object
	Offset int64
	// Closure is a closure that the scanned code made and Free what it captured.
	Closure *ssa.Function
	Free    []*Fact
	// Parts holds the known words of a struct or elements of a tuple.
	Parts []Part
	// Fixed tells that the value depends on the position of a lane.
	Fixed bool
	// Place tells that Values lead to a lane at some position. The value depends
	// on that position once the scan no longer knows Values.
	Place bool
	// View tells that the value can lead to several lanes, such as a slice of
	// the slots. Code that reads all of them other than with a loop that the
	// scan accepts can depend on their order.
	View   bool
	Choice int  // the number of the choice that a number comes from, or 0
	Own    bool // an interface with a pointer to the own lane or the other of two
	id     int  // of the shared copy
}

// factKey identifies the contents of a fact.
type factKey struct {
	index, leads, null, empty, maybe, fixed, place, view, own bool
	object                                                    *Object
	offset                                                    int64
	fn                                                        *ssa.Function
	choice                                                    int
	lists                                                     string // Values, free and parts
}

type Part struct {
	At int64
	*Fact
}

// Intern returns the shared copy of f. Free and Parts must refer to
// facts interned by this scan. The result retains the input slices.
func (c *Facts) Intern(f Fact) *Fact {
	var buf [128]byte
	lists := binary.AppendVarint(buf[:0], int64(len(f.Values)))
	for _, v := range f.Values {
		lists = binary.AppendVarint(lists, v)
	}
	lists = binary.AppendVarint(lists, int64(len(f.Free)))
	for _, g := range f.Free {
		lists = binary.AppendVarint(lists, int64(g.number()))
	}
	for _, p := range f.Parts {
		lists = binary.AppendVarint(binary.AppendVarint(lists, p.At), int64(p.number()))
	}
	key := factKey{f.Index, f.Leads, f.Null, f.Empty, f.Maybe, f.Fixed, f.Place, f.View, f.Own, f.Object, f.Offset, f.Closure, f.Choice, ""}
	// Keep the temporary list key separate from the one the map owns.
	probe := key
	probe.lists = string(lists)
	if old := c.facts[probe]; old != nil {
		return old
	}
	saved := f
	saved.id = len(c.facts) + 1
	key.lists = string(lists)
	c.facts[key] = &saved
	return &saved
}

// number returns the number of a shared fact, or 0 for none.
func (f *Fact) number() int {
	if f == nil {
		return 0
	}
	if f.id == 0 {
		panic("lane: fact used before interning")
	}
	return f.id
}

// Part returns what a struct or tuple holds at a position.
func (f *Fact) Part(at int64) *Fact {
	for _, p := range f.Parts {
		if p.At == at {
			return p.Fact
		}
	}
	return nil
}

// Structured packs the parts of a value, leaving out empty ones.
func (c *Facts) Structured(parts []Part) *Fact {
	parts = slices.DeleteFunc(parts, func(p Part) bool { return p.Fact == nil || p.Fact == c.Clean })
	if len(parts) == 0 {
		return c.Clean
	}
	slices.SortFunc(parts, func(a, b Part) int { return int(a.At - b.At) })
	return c.Intern(Fact{Parts: parts})
}

// HoldsIndex reports whether a holder of the value can read the actor's index
// from it, other than by calling it.
func (f *Fact) HoldsIndex() bool {
	return f.contains(func(f *Fact) bool { return f.Index || f.Leads }, true)
}

// contains follows parts and object cells, but not captured variables. A
// struct in a slice can refer back to the same slice through a field.
func (f *Fact) contains(match func(*Fact) bool, followEscaped bool) bool {
	seen := map[*Object]bool{}
	var walk func(*Fact) bool
	walk = func(f *Fact) bool {
		if match(f) {
			return true
		}
		if o := f.Object; o != nil && !seen[o] && (followEscaped || !o.Escaped) {
			seen[o] = true
			for _, cell := range o.Cells {
				if walk(cell) {
					return true
				}
			}
		}
		return slices.ContainsFunc(f.Parts, func(p Part) bool { return walk(p.Fact) })
	}
	return walk(f)
}

// Join returns what holds for a value that is either a or b. It reports false
// if only one of them comes from the index, or both in different ways.
func (c *Facts) Join(a, b *Fact) (*Fact, bool) {
	switch {
	case a == nil || a == b:
		return b, true
	case b == nil:
		return a, true
	case a.Empty && b.Values != nil, b.Empty && a.Values != nil:
		// Both lengths are possible.
	case a.Null && !b.Index && !b.Leads:
		// Using a nil value panics, so only the other one matters.
		return c.orNil(b, a), true
	case b.Null && !a.Index && !a.Leads:
		return c.orNil(a, b), true
	}
	f := Fact{Index: a.Index, Leads: a.Leads, Place: a.Place && b.Place, View: a.View || b.View, Own: a.Own || b.Own, Choice: a.Choice, Maybe: a.Maybe || b.Maybe || a.Null || b.Null}
	if a.Index != b.Index || a.Leads != b.Leads || (a.Index || a.Leads) && !slices.Equal(a.Values, b.Values) {
		return c.Intern(Fact{Index: true}), false
	}
	if slices.Equal(a.Values, b.Values) {
		f.Values = a.Values
	}
	if a.Object == b.Object && a.Object != nil {
		f.Object, f.Offset = a.Object, a.Offset
		if a.Offset != b.Offset {
			f.Offset = -1
		}
	}
	if a.Closure == b.Closure && slices.Equal(a.Free, b.Free) {
		f.Closure, f.Free = a.Closure, a.Free
	}
	ok := true
	for _, p := range a.Parts {
		q := b.Part(p.At)
		if q == nil {
			q = c.Clean
		}
		part, same := c.Join(p.Fact, q)
		ok = ok && same
		f.Parts = append(f.Parts, Part{p.At, part})
	}
	for _, p := range b.Parts {
		if a.Part(p.At) == nil {
			part, same := c.Join(c.Clean, p.Fact)
			ok = ok && same
			f.Parts = append(f.Parts, Part{p.At, part})
		}
	}
	slices.SortFunc(f.Parts, func(a, b Part) int { return int(a.At - b.At) })
	f.Fixed = a.Fixed || b.Fixed
	for _, was := range []*Fact{a, b} {
		if was.Values != nil && f.Values == nil || was.Object != nil && (f.Object == nil || f.Offset < 0) || was.Closure != nil && f.Closure == nil {
			f.Fixed = f.Fixed || c.Tells(was)
		}
	}
	if a.Choice != b.Choice {
		f.Fixed, f.Choice = f.Fixed || c.Named(a) || c.Named(b), 0
	}
	return c.Intern(f), ok
}

// WithPosition returns f with the positional dependency of an alternative value.
func (c *Facts) WithPosition(f, other *Fact) *Fact {
	next := *f
	next.Fixed = f.Fixed || other.Fixed
	return c.Intern(next)
}

// orNil returns f for a value that can also be nil.
func (c *Facts) orNil(f, null *Fact) *Fact {
	next := *c.WithPosition(f, null)
	next.Maybe = !f.Null
	return c.Intern(next)
}

// Lost reports whether a join of a fact dropped an object or a closure, whose
// uses the scan then no longer sees.
func Lost(from, to *Fact) bool {
	return from != nil && (from.Object != nil && to.Object == nil || from.Closure != nil && to.Closure == nil ||
		slices.ContainsFunc(from.Parts, func(p Part) bool {
			if next := to.Part(p.At); next != nil {
				return Lost(p.Fact, next)
			}
			return p.Traced()
		}))
}

// Traced reports whether the scan knows a variable or a closure in the value, so
// that it has to see every use.
func (f *Fact) Traced() bool {
	return f.Object != nil || f.Closure != nil || slices.ContainsFunc(f.Parts, func(p Part) bool { return p.Traced() })
}

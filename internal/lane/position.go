package lane

import (
	"slices"

	"golang.org/x/tools/go/ssa"
)

// ChoiceID identifies a call site across passes of the scan.
func (c *Facts) ChoiceID(key *ssa.Call) int {
	id, ok := c.choiceIDs[key]
	if !ok {
		id = len(c.choices)
		c.choiceIDs[key] = id
		c.choices = append(c.choices, false)
	}
	return id
}

// MarkChoice records that an actor used this choice to select a lane.
// Report whether another pass may learn something from the selection.
func (c *Facts) MarkChoice(id int) bool {
	if c.choices[id] {
		return false
	}
	c.choices[id] = true
	return true
}

// Named reports whether a number came from a choice that selects a lane. The
// state shows the lane only as long as an actor holds the number itself.
func (c *Facts) Named(f *Fact) bool { return c.choices[f.Choice] }

// Holds reports whether a value, or what it leads to, depends on the position
// of a lane.
func (c *Facts) Holds(f *Fact) bool { return c.within(f, c.Named) }

// Tells reports whether an actor can tell the position of a lane from a value
// that may be this one or another.
func (c *Facts) Tells(f *Fact) bool {
	known := func(f *Fact) bool { return f.Place || c.Named(f) }
	return known(f) || c.within(f, known)
}

// Ordered reports whether code that reads everything that a value leads to can
// depend on the order of the lanes. A closure reads nothing until it runs, and
// the scan looks at its code.
func (c *Facts) Ordered(f *Fact) bool {
	return f.contains(func(f *Fact) bool { return f.View }, true)
}

// Carries reports whether memory that gets a value leads to a lane because of
// its position. What a closure captured does not count, since the scan looks at
// its code with these values.
func (c *Facts) Carries(f *Fact) bool {
	return c.Holds(f) || f.contains(func(f *Fact) bool {
		return f.Closure == nil && (f.Place || c.Named(f))
	}, false)
}

// within reports whether a value depends on the position of a lane, or if it
// leads to one that does or that is accepted.
func (c *Facts) within(f *Fact, accept func(*Fact) bool) bool {
	seen := map[*Object]bool{}
	var walk func(*Fact) bool
	inner := func(f *Fact) bool { return accept(f) || walk(f) }
	walk = func(f *Fact) bool {
		if o := f.Object; o != nil && !seen[o] {
			seen[o] = true
			for _, cell := range o.Cells {
				if inner(cell) {
					return true
				}
			}
		}
		return f.Fixed || slices.ContainsFunc(f.Free, inner) || slices.ContainsFunc(f.Parts, func(p Part) bool { return inner(p.Fact) })
	}
	return walk(f)
}

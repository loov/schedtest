package lane

import (
	"testing"

	"golang.org/x/tools/go/ssa"
)

func TestLaneIndexAfterCycle(t *testing.T) {
	o := &Object{}
	f := &Fact{Object: o}
	other := &Fact{}
	o.Cells = map[int64]*Fact{0: {Parts: []Part{{0, f}, {1, other}}}}
	c := NewFacts()
	if f.HoldsIndex() || c.Carries(f) {
		t.Fatal("cycle alone names no worker")
	}
	other.Index, other.Place = true, true
	if !f.HoldsIndex() || !c.Carries(f) {
		t.Fatal("missed worker after cycle")
	}
	o.Escaped = true
	if !f.HoldsIndex() || c.Carries(f) {
		t.Fatal("escaped object")
	}
}

func BenchmarkLaneFact(b *testing.B) {
	c := NewFacts()
	f := Fact{Values: []int64{0, 1, 2, 3}}
	want := c.Intern(f)
	b.ReportAllocs()
	for b.Loop() {
		if c.Intern(f) != want {
			b.Fatal("fact changed")
		}
	}
}

func TestJoinIndices(t *testing.T) {
	c := NewFacts()
	index := c.Intern(Fact{Index: true, Values: []int64{0, 1}})
	other := c.Intern(Fact{Index: true, Values: []int64{1, 0}})
	value := c.Intern(Fact{Values: []int64{0, 1}})
	for _, alt := range []*Fact{other, value, c.Clean} {
		x := c.Structured([]Part{{2, index}})
		y := c.Structured([]Part{{2, alt}})
		for _, pair := range [][2]*Fact{{x, y}, {y, x}} {
			if got, ok := c.Join(pair[0], pair[1]); ok || !got.HoldsIndex() {
				t.Fatalf("lost an ambiguous index in a field: %+v, %v", got, ok)
			}
		}
	}
	if got, ok := c.Join(index, c.Intern(Fact{Index: true, Values: []int64{0, 1}})); !ok || got != index {
		t.Fatal("failed to reuse equivalent indices")
	}
}

func TestChoiceDiscovery(t *testing.T) {
	c := NewFacts()
	key := new(ssa.Call)
	choice := c.ChoiceID(key)
	f := c.Intern(Fact{Choice: choice})
	closure := c.Intern(Fact{Closure: new(ssa.Function), Free: []*Fact{f}})
	if c.Holds(closure) {
		t.Fatal("ordinary choice pinned a lane")
	}
	if !c.MarkChoice(choice) || c.MarkChoice(c.ChoiceID(key)) {
		t.Fatal("choice must change the scan once")
	}
	if !c.Holds(closure) || c.Named(c.Clean) {
		t.Fatal("failed to track the captured choice")
	}
	joined, ok := c.Join(f, c.Clean)
	if !ok || joined.Choice != 0 || !joined.Fixed {
		t.Fatalf("forgot position after joining different choices: %+v", joined)
	}
	if NewFacts().ChoiceID(new(ssa.Call)) != choice {
		t.Fatal("choice IDs leaked across scans")
	}
}

func TestStorePasses(t *testing.T) {
	c := NewFacts()
	o := NewObject(new(ssa.MakeSlice), Context{})
	v := c.Intern(Fact{Values: []int64{2, 3}})
	pair := c.Structured([]Part{{1, v}, {0, c.Intern(Fact{Null: true})}})
	refuse := func(_ ssa.Instruction, msg string) { t.Fatal(msg) }
	escape := func(_ *Fact, _ ssa.Instruction, msg string) { t.Fatal(msg) }
	for pass := range 2 {
		o.Store(4, pair, new(ssa.Store))
		if pass == 0 && c.Load(o, 5, 1) != c.Clean {
			t.Fatal("saw an unsettled store")
		}
		if changed := c.Settle(o, refuse, escape); changed != (pass == 0) {
			t.Fatal("wrong convergence on pass", pass)
		}
		if c.Load(o, 4, 2) != pair || c.Load(o, 5, 1) != v || !o.Unset(4, 1) {
			t.Fatal("lost the field or the possible zero value")
		}
	}
	o.Escaped = true
	if c.Load(o, 5, 1) != c.Clean {
		t.Fatal("trusted storage after escape")
	}
}

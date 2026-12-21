package modeltest

import (
	"strings"
	"sync"
	"testing"

	"github.com/loov/schedtest"
)

// flow counts up between the places an old value can come from, so the
// value tells which one an assert used.
type flow struct {
	a, b sync.Mutex
	cond *sync.Cond
	gate turnstile
	till register
	n    int
}

func (c *flow) entry(want int) {
	c.n++
	//schedtest:assert old(c.n) == want
}

func (c *flow) lock(want int) {
	c.n++
	c.a.Lock()
	defer c.a.Unlock()
	c.n++
	//schedtest:assert old(c.n) == want
}

func (c *flow) unlocked(want int) {
	c.n++
	c.a.Lock()
	c.n++
	c.a.Unlock()
	//schedtest:assert old(c.n) == want
}

func (c *flow) inner(want int) {
	c.a.Lock()
	c.n++
	c.b.Lock()
	c.n++
	//schedtest:assert old(c.n) == want
	c.b.Unlock()
	c.a.Unlock()
}

func (c *flow) outer(want int) {
	c.n++
	c.a.Lock()
	c.n++
	c.b.Lock()
	c.b.Unlock()
	//schedtest:assert old(c.n) == want
	c.a.Unlock()
}

func (c *flow) crossed(want int) {
	c.a.Lock()
	c.n++
	c.b.Lock()
	c.n++
	c.a.Unlock()
	//schedtest:assert old(c.n) == want
	c.b.Unlock()
}

// otherLock takes and releases another lock on one path only.
func (c *flow) otherLock(want int) {
	c.n++
	c.a.Lock()
	c.n++
	if c.n > 1 {
		c.b.Lock()
		c.b.Unlock()
	}
	//schedtest:assert old(c.n) == want
	c.a.Unlock()
}

// branchLock holds the lock only inside a branch before the assert.
func (c *flow) branchLock(want int) {
	c.n++
	if c.n > 0 {
		c.a.Lock()
		c.n++
		c.a.Unlock()
	}
	//schedtest:assert old(c.n) == want
}

// gotoBefore loops with goto before it takes the lock.
func (c *flow) gotoBefore(want int) {
again:
	c.n++
	if c.n < 3 {
		goto again
	}
	c.a.Lock()
	c.n++
	//schedtest:assert old(c.n) == want
	c.a.Unlock()
}

// gotoWithin loops with goto while it holds the lock.
func (c *flow) gotoWithin(want int) {
	c.n++
	c.a.Lock()
again:
	c.n++
	//schedtest:assert old(c.n) == want
	if c.n < 4 {
		goto again
	}
	c.a.Unlock()
}

// gotoAcross takes the same lock again each time round.
func (c *flow) gotoAcross(want int) {
again:
	c.n++
	c.a.Lock()
	c.n++
	//schedtest:assert old(c.n) == want || c.n < 4
	c.a.Unlock()
	if c.n < 4 {
		goto again
	}
}

// gotoOut leaves past the assert.
func (c *flow) gotoOut(want int) {
	c.n++
	c.a.Lock()
	if c.n > 9 {
		goto out
	}
	c.n++
	//schedtest:assert old(c.n) == want
out:
	c.a.Unlock()
}

// gotoIn jumps to a label before the lock, past a return.
func (c *flow) gotoIn(want int) {
	c.n++
	if c.n > 0 {
		goto in
	}
	return
in:
	for range 1 {
		c.a.Lock()
		c.n++
		//schedtest:assert old(c.n) == want
		c.a.Unlock()
	}
}

func (c *flow) fallsThrough(want int) {
	c.n++
	c.a.Lock()
	switch {
	case c.n > 0:
		c.n++
		fallthrough
	case c.n > 9:
		c.n++
		//schedtest:assert old(c.n) == want
	}
	c.a.Unlock()
}

// otherClause changes the lock in a clause that does not lead here.
func (c *flow) otherClause(want int) {
	c.n++
	c.a.Lock()
	switch {
	case c.n > 9:
		c.a.Unlock()
		c.a.Lock()
	default:
		c.n++
		//schedtest:assert old(c.n) == want
	}
	c.a.Unlock()
}

// continueOuter releases the lock on the way to the next outer iteration.
func (c *flow) continueOuter(want int) {
outer:
	for i := range 2 {
		c.n++
		c.a.Lock()
		for range 1 {
			if i == 0 {
				c.a.Unlock()
				continue outer
			}
			c.n++
			//schedtest:assert old(c.n) == want
		}
		c.a.Unlock()
	}
}

// breakOuter releases the lock and leaves both loops.
func (c *flow) breakOuter(want int) {
	c.n++
	c.a.Lock()
outer:
	for {
		for {
			c.n++
			//schedtest:assert old(c.n) == want
			if c.n > 3 {
				c.a.Unlock()
				break outer
			}
		}
	}
}

// breakUnlocked holds no lock on any path past the loop.
func (c *flow) breakUnlocked(want int) {
	c.n++
	c.a.Lock()
	for {
		c.n++
		if c.n > 3 {
			c.a.Unlock()
			break
		}
	}
	//schedtest:assert old(c.n) == want
}

func (c *flow) selects(want int) {
	c.n++
	select {
	case <-make(chan int):
		c.b.Lock()
		c.b.Unlock()
	default:
		c.a.Lock()
		c.n++
		//schedtest:assert old(c.n) == want
		c.a.Unlock()
	}
}

func (c *flow) typeSwitch(want int) {
	c.n++
	c.a.Lock()
	switch v := any(c).(type) {
	case *flow:
		v.n++
		//schedtest:assert old(c.n) == want
	}
	c.a.Unlock()
}

// literal saves the value when the literal starts.
func (c *flow) literal(want int) {
	c.n++
	c.a.Lock()
	c.n++
	func() {
		c.n++
		//schedtest:assert old(c.n) == want
	}()
	c.a.Unlock()
}

// literalJump has a goto inside a literal, which stays there.
func (c *flow) literalJump(want int) {
	c.n++
	c.a.Lock()
	func() {
	again:
		c.n++
		if c.n < 3 {
			goto again
		}
	}()
	//schedtest:assert old(c.n) == want
	c.a.Unlock()
}

// unused has a literal that nothing calls here.
func (c *flow) unused(want int) {
	c.n++
	c.a.Lock()
	unlock := func() { c.a.Unlock() }
	c.n++
	//schedtest:assert old(c.n) == want
	unlock()
}

func (c *flow) labeledLock(want int) {
	c.n++
	if c.n > 9 {
		goto take
	}
take:
	c.a.Lock()
	c.n++
	//schedtest:assert old(c.n) == want
	c.a.Unlock()
}

// waitLoop counts as taking the lock, also when it does not wait.
func (c *flow) waitLoop(want int) {
	c.a.Lock()
	c.n++
	for c.n < 0 {
		c.cond.Wait()
	}
	c.n++
	//schedtest:assert old(c.n) == want
	c.a.Unlock()
}

// nextIteration takes another lock only after the assert, and releases it.
func (c *flow) nextIteration(want int) {
	c.n++
	c.a.Lock()
	for range 2 {
		c.n++
		//schedtest:assert old(c.n) == want
		c.b.Lock()
		c.b.Unlock()
	}
	c.a.Unlock()
}

// turnstile is a lock of the program, and register a type with methods that
// only have the names of one.
type turnstile struct{ mu sync.Mutex }

func (t *turnstile) Lock()   { t.mu.Lock() }
func (t *turnstile) Unlock() { t.mu.Unlock() }

type register struct{ mu sync.Mutex }

func (r *register) Lock() error { r.mu.Lock(); return nil }
func (r *register) Unlock()     { r.mu.Unlock() }

func (c *flow) ownLock(want int) {
	c.n++
	c.gate.Lock()
	c.n++
	//schedtest:assert old(c.n) == want
	c.gate.Unlock()
}

func (c *flow) noLock(want int) {
	c.n++
	c.a.Lock()
	c.n++
	c.till.Lock()
	c.till.Unlock()
	//schedtest:assert old(c.n) == want
	c.a.Unlock()
}

// shadowed takes the lock of another flow under the same name.
func (c *flow) shadowed(want int) {
	other := &flow{}
	c.n++
	c.a.Lock()
	{
		c := other
		c.a.Lock()
		c.a.Unlock()
	}
	c.n++
	//schedtest:assert old(c.n) == want
	c.a.Unlock()
}

// TestOldFlow checks which value old has under each kind of control flow.
// Every case also runs with the wrong value, which shows that the assert
// runs. TestOldPaths has the flows that do not load.
func TestOldFlow(t *testing.T) {
	names := []string{
		"entry", "lock", "unlocked", "inner", "outer", "crossed", "otherLock", "branchLock",
		"gotoBefore", "gotoWithin", "gotoAcross", "gotoOut", "gotoIn",
		"fallsThrough", "otherClause", "continueOuter", "breakOuter", "breakUnlocked", "selects", "typeSwitch",
		"literal", "literalJump", "unused", "labeledLock", "waitLoop", "nextIteration", "ownLock", "noLock",
		"shadowed",
	}
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		c := &flow{}
		c.cond = sync.NewCond(&c.a)
		s.Go("a", func(a *schedtest.Actor) {
			cases := []struct {
				run  func(int)
				want int
			}{
				{c.entry, 0}, {c.lock, 1}, {c.unlocked, 0}, {c.inner, 1}, {c.outer, 1}, {c.crossed, 1}, {c.otherLock, 1}, {c.branchLock, 0},
				{c.gotoBefore, 3}, {c.gotoWithin, 1}, {c.gotoAcross, 3}, {c.gotoOut, 1}, {c.gotoIn, 1},
				{c.fallsThrough, 1}, {c.otherClause, 1}, {c.continueOuter, 2}, {c.breakOuter, 1}, {c.breakUnlocked, 0}, {c.selects, 1}, {c.typeSwitch, 1},
				{c.literal, 2}, {c.literalJump, 1}, {c.unused, 1}, {c.labeledLock, 1}, {c.waitLoop, 1}, {c.nextIteration, 1}, {c.ownLock, 1}, {c.noLock, 1},
				{c.shadowed, 1},
			}
			i := a.Choose("case", len(cases))
			cases[i].run(cases[i].want + a.Choose("wrong", 2))
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	for i, name := range names {
		for wrong := range 2 {
			err := runCase(t, m, map[string]int{"case": i, "wrong": wrong}, len(names))
			if wrong == 0 && err != nil || wrong == 1 && (err == nil || !strings.Contains(err.Error(), "flow."+name+" assert old(c.n) == want")) {
				t.Errorf("%s with %d added: %v", name, wrong, err)
			}
		}
	}
}

// runCase runs the only actor of m to its end or its first failure. picks
// gives the variant of each named choice, and count the number of variants
// the choice "case" must have.
func runCase(t *testing.T, m schedtest.Machine[schedtest.ModelState], picks map[string]int, count int) error {
	t.Helper()
	state := m.Initial
	for m.Check(state) == nil {
		label, n := m.Offer(state, 0)
		if n == 0 {
			break
		}
		if label == "case" && n != count {
			t.Fatalf("%d cases, %d names", n, count)
		}
		state = m.Resume(state, schedtest.Choice{Label: label, Variant: picks[label]})
	}
	return m.Check(state)
}

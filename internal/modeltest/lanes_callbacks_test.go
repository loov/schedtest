package modeltest

import (
	"fmt"
	"strings"
	"testing"

	"github.com/loov/schedtest"
)

// The programs in this file run code of their own only because a call of the
// library does, such as the Locker of a Cond and the factory of a Pool.

// lockerProgram gives the reader a Cond whose Locker runs the code UNLOCK and
// LOCK. One of the setup lines or the reader itself puts them together.
const lockerProgram = `
type locker%[1]d struct {
	mu    sync.Mutex
	slots []int
	limit *int
	n     int
}

func (p *locker%[1]d) Unlock() { %[2]s; p.mu.Unlock() }
func (p *locker%[1]d) Lock()   { p.mu.Lock(); %[3]s }

type plain%[1]d struct{ p *locker%[1]d }

func (l plain%[1]d) Unlock() { l.p.Unlock() }
func (l plain%[1]d) Lock()   { l.p.Lock() }

type wrap%[1]d struct{ *locker%[1]d }
type hold%[1]d struct{ sync.Locker }
type typed%[1]d[T any] struct{ p T }

func (l *typed%[1]d[T]) Unlock() { any(l.p).(*locker%[1]d).Unlock() }
func (l *typed%[1]d[T]) Lock()   { any(l.p).(*locker%[1]d).Lock() }

func s%[1]d(s *schedtest.Scenario) {
	type keeper struct {
		sync.Cond
		other *sync.Cond
	}
	slots, count, limit := make([]int, 3), 0, 3
	l, parked := &locker%[1]d{slots: slots, limit: &limit}, make(chan bool)
	conds, k := map[int]*sync.Cond{}, &keeper{}
	c := sync.NewCond(new(sync.Mutex))
	%[4]s
	for id := range worker(3) {
		s.Go("worker", func(a *schedtest.Actor) { slots[id] = 1; count++ })
	}
	s.Go("reader", func(a *schedtest.Actor) {
		%[5]s
		l.mu.Lock()
		close(parked)
		c.Wait()
		n := 0
		for i := 0; i < limit; i++ {
			n += slots[i]
		}
		if n == 0 && count > 0 {
			panic("asymmetric")
		}
	})
	s.Go("waker", func(a *schedtest.Actor) {
		<-parked
		l.mu.Lock()
		l.mu.Unlock()
		%[6]s
	})
	_, _, _, _ = conds, k, c, l
	schedtest.Lanes(s, 0, slots)
}
`

// lockerConds lists ways to give a Cond the Locker, as code of the setup and of
// the reader and a call that wakes the reader.
var lockerConds = [][3]string{
	{"c = sync.NewCond(l)", "", "c.Broadcast()"},
	{"c = sync.NewCond(l)", "", "c.Signal()"},
	{"c = &sync.Cond{L: l}", "", "c.Broadcast()"},
	{"c.L = l", "", "c.Broadcast()"},
	{"", "c.L = l", "c.Broadcast()"},
	{"conds[0] = sync.NewCond(l)", "c := conds[0]", "conds[0].Broadcast()"},
	{"", "c := sync.NewCond(l); conds[0] = c", "conds[0].Broadcast()"},
	{"k.L = l", "c := k", "k.Broadcast()"},
	{"k.L = l", "c := &k.Cond", "k.Broadcast()"},
	{"k.other = sync.NewCond(l)", "c := k.other", "k.other.Broadcast()"},
	{"c = sync.NewCond(plain%d{l})", "", "c.Broadcast()"},
	{"c = sync.NewCond(wrap%d{l})", "", "c.Broadcast()"},
	{"c = sync.NewCond(hold%d{l})", "", "c.Broadcast()"},
	{"c = sync.NewCond(&hold%d{l})", "", "c.Broadcast()"},
	{"c = sync.NewCond(&typed%d[*locker%[1]d]{l})", "", "c.Broadcast()"},
}

// lockerBodies lists code that tells the lanes apart by itself or that changes
// the bound of a loop, so that the loop does.
var lockerBodies = []string{
	"if p.slots[2] == 1 && p.slots[0]+p.slots[1] == 0 { panic(\"asymmetric\") }",
	"*p.limit = 2",
	"func() { *p.limit = 2 }()",
}

func lockerSource(i int, unlock, lock string, cond [3]string) string {
	setup := strings.ReplaceAll(strings.ReplaceAll(cond[0], "%[1]d", "%d"), "%d", fmt.Sprint(i))
	return fmt.Sprintf(lockerProgram, i, unlock, lock, setup, cond[1], cond[2])
}

// TestLaneLockers runs a Locker that tells the lanes apart in Cond.Wait alone.
func TestLaneLockers(t *testing.T) {
	var programs []string
	for _, cond := range lockerConds {
		for _, body := range lockerBodies {
			programs = append(programs, lockerSource(len(programs), body, "", cond), lockerSource(len(programs)+1, "", body, cond))
		}
	}
	if n := testLaneSources(t, programs, schedtest.ModelConfig{}); n[1] > 0 || n[3] > 0 {
		t.Errorf("%d of %d programs pass the full search, and the scan accepts %d", n[1], len(programs), n[3])
	}
}

// TestLaneFairLockers checks that a Locker that treats the lanes alike keeps the
// reduction.
func TestLaneFairLockers(t *testing.T) {
	var programs []string
	for _, cond := range lockerConds {
		if strings.Contains(cond[1], "conds[0] = c") {
			continue // the map leads to the slots, whatever the Locker does
		}
		bodies := []string{"", "p.n++", "for i := range p.slots { p.n += p.slots[i] }"}
		if !strings.HasPrefix(cond[0], "c") || strings.HasPrefix(cond[0], "conds") || strings.Contains(cond[0], "hold") || strings.Contains(cond[0], "typed") {
			bodies = bodies[:2] // the scan does not know the receiver
		}
		for _, body := range bodies {
			programs = append(programs, lockerSource(len(programs), body, body, cond))
		}
	}
	// The Locker of the library has no other code.
	for _, own := range [][2]string{{"rw.RLock()", "sync.NewCond(rw.RLocker())"}, {"rw.Lock()", "sync.NewCond(&rw)"}, {"mu.Lock()", "sync.NewCond(&mu)"}} {
		source := lockerSource(len(programs), "", "", [3]string{"var rw sync.RWMutex; var mu sync.Mutex; _, _ = &rw, &mu; c = " + own[1], "", "c.Broadcast()"})
		other := strings.NewReplacer("rw.RLock", "rw.Lock").Replace(own[0])
		source = strings.Replace(source, "\t\tl.mu.Lock()\n\t\tclose", "\t\t"+own[0]+"\n\t\tclose", 1)
		programs = append(programs, strings.Replace(source, "\t\tl.mu.Lock()\n\t\tl.mu.Unlock()", "\t\t"+other+"\n\t\t"+strings.Replace(other, "Lock", "Unlock", 1), 1))
	}
	if n := testLaneSources(t, programs, schedtest.ModelConfig{}); n[2] != len(programs) {
		t.Errorf("symmetry reduces %d of %d programs", n[2], len(programs))
	}
}

// poolProgram gets a value from a Pool with the factory make%d.
const poolProgram = `
var pool%[1]d sync.Pool
var slots%[1]d = make([]int, 3)
var limit%[1]d, made%[1]d = 3, 0

func make%[1]d() any { %[2]s }

func s%[1]d(s *schedtest.Scenario) {
	slots, count := slots%[1]d, 0
	for id := range worker(3) {
		s.Go("worker", func(a *schedtest.Actor) { slots[id] = 1; count++ })
	}
	s.Go("reader", func(a *schedtest.Actor) {
		x := pool%[1]d.Get()
		a.Step("got")
		n := 0
		for i := 0; i < limit%[1]d; i++ {
			n += slots[i]
		}
		if %[3]s {
			panic("asymmetric")
		}
	    _ = x
	})
	schedtest.Lanes(s, 0, slots)
}
`

func testPools(t *testing.T, factories [][2]string) (n [4]int) {
	cfg := schedtest.ModelConfig{FreshGlobals: true, Pools: map[string]string{}}
	var programs []string
	for i, f := range factories {
		programs = append(programs, fmt.Sprintf(poolProgram, i, strings.ReplaceAll(f[0], "%d", fmt.Sprint(i)), f[1]))
		cfg.Pools[fmt.Sprintf("probe.pool%d", i)] = fmt.Sprintf("make%d", i)
	}
	return testLaneSources(t, programs, cfg)
}

// TestLanePools runs a factory that tells the lanes apart in Pool.Get alone.
func TestLanePools(t *testing.T) {
	factories := [][2]string{
		{"if slots%d[2] == 1 && slots%d[0]+slots%d[1] == 0 { panic(\"asymmetric\") }; return 0", "false"},
		{"func(x []int) { if x[2] == 1 && x[0]+x[1] == 0 { panic(\"asymmetric\") } }(slots%d); return 0", "false"},
		{"limit%d = 2; return 0", "n == 0 && count > 0"},
		{"set := func(p *int) { *p = 2 }; set(&limit%d); return 0", "n == 0 && count > 0"},
		{"return slots%d[2]", "x.(int) == 1 && count == 1"},
		{"return &slots%d[2]", "*x.(*int) == 1 && count == 1"},
		{"return slots%d[2:]", "x.([]int)[0] == 1 && count == 1"},
		{"return pair{0, slots%d[2]}", "x.(pair).b == 1 && count == 1"},
		{"p := &slots%d[2]; return func() int { return *p }", "x.(func() int)() == 1 && count == 1"},
	}
	if n := testPools(t, factories); n[1] > 0 || n[3] > 0 {
		t.Errorf("%d of %d programs pass the full search, and the scan accepts %d", n[1], len(factories), n[3])
	}
}

// TestLaneFairPools checks that other factories keep the reduction.
func TestLaneFairPools(t *testing.T) {
	factories := [][2]string{
		{"return nil", "n > 3"},
		{"return new(int)", "n > 3 || *x.(*int) > 0"},
		{"made%d++; return made%d", "n > 3"},
		{"for i := range slots%d { made%d += slots%d[i] }; return 0", "n > 3"},
		{"return func() int { return 1 }", "x.(func() int)()+n > 4"},
	}
	if n := testPools(t, factories); n[2] != len(factories) {
		t.Errorf("symmetry reduces %d of %d programs", n[2], len(factories))
	}
}

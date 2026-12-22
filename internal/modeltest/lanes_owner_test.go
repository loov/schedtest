package modeltest

import (
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/loov/schedtest"
)

// The programs in this file give each worker setup data of its own, in which a
// step stores a reference to the data of another worker. They treat all workers
// alike. With three or more of them, two can trade places while the data of a
// third one refers to them.

const ownerHelpers = `
type spot struct {
	n int
	s *spot
}
type record struct {
	k    int
	s    *spot
	o    *record
	any  any
	err  error
	f    func() int
	list []*spot
	pair [2]*spot
	in   struct{ s *spot }
	next *record
	tm   *time.Timer
	mu   sync.Mutex
	m    map[int]*spot
	ch   chan int
}
type spotErr struct{ s *spot }

func (e *spotErr) Error() string { return "spot" }
`

// ownerScenario has the workers, their setup, the sections of a worker and the
// number at which it fails.
const ownerScenario = `
func s%d(s *schedtest.Scenario) {
	const n = %d
	slots := make([]spot, n)
	recs := make([]*record, n)
	var mu sync.Mutex
	var total int
	var owner *spot
	var last *record
	var box any
	var err error
	var hook func() int
	var ch chan *record
	for i := range recs {
		recs[i] = &record{next: &record{}}
	}
	for id := range worker(n) {
		own := recs[id]
		var mine *spot
		%s
%s		s.Go("worker", func(a *schedtest.Actor) {
			x := 0
%s			mu.Lock()
			if (total*5+own.k*3+slots[id].n*2+x)%%11 == %d {
				panic("found")
			}
			mu.Unlock()
		})
		_, _ = mine, own
	}
	_, _, _, _, _, _, _ = owner, last, box, err, hook, total, ch
	schedtest.Lanes(s, 0, slots)
}
`

var ownerSetups = []string{
	"", "own = &record{next: &record{}}", "own.s = &slots[id]", "own.f = func() int { return slots[id].n }", "mine = &slots[id]",
	"own.next.s = &slots[id]", "own.any = &slots[id]", "own.tm = time.NewTimer(3)", "own.list = make([]*spot, 0, 4)",
}

// ownerSteps come in rows of one shape: a statement that publishes the data of
// a worker, one that stores what is there in the data of a worker, and one that
// uses that.
var ownerSteps = [][3]string{
	{"owner = &slots[id]", "own.s = owner", "if own.s != nil { own.s.n++ }"},
	{"if owner == nil { owner = &slots[id] }", "own.next.s = owner", "if own.next.s == &slots[id] { total++ }"},
	{"last = own", "own.o = last", "if own.o != nil { own.o.k++ }"},
	{"last = own", "own.next.o = last", "if own.next.o != nil && own.next.o != own { own.next.o.k++ }"},
	{"box = &slots[id]", "own.any = box", "if s, ok := own.any.(*spot); ok { s.n++ }"},
	{"box = own", "own.any = box", "if r, ok := own.any.(*record); ok { r.k++ }"},
	{"hook = func() int { return slots[id].n }", "own.f = hook", "if own.f != nil { x += own.f() }"},
	{"hook = func() int { own.k++; return own.k }", "own.f = hook", "if own.f != nil { total += own.f() }"},
	{"owner = &slots[id]", "mine = owner", "if mine != nil && mine != &slots[id] { mine.n++ }"},
	{"owner = &slots[id]", "own.f = func() int { return owner.n }", "if own.f != nil { total += own.f() }"},
	{"err = &spotErr{&slots[id]}", "own.err = err", "{ var e *spotErr; if errors.As(own.err, &e) { e.s.n++ } }"},
	{"owner = &slots[id]", "if len(own.list) < 2 { own.list = append(own.list, owner) }", "for _, s := range own.list { if s != nil { s.n++ } }"},
	{"owner = &slots[id]", "own.pair[1] = own.pair[0]; own.pair[0] = owner", "if own.pair[0] == own.pair[1] { total++ }"},
	{"owner = &slots[id]", "own.in.s = owner", "if own.in.s != nil { own.in.s.n++ }"},
	{"owner = &slots[id]", "slots[id].s = owner", "if slots[id].s != nil { slots[id].s.n++ }"},
	{"select { case ch <- own: default: }", "select { case own.o = <-ch: default: }", "if own.o == own { x++ } else if own.o != nil { own.o.k++ }"},
	{"last = own; if own.tm == nil { own.tm = time.AfterFunc(5, func() { mu.Lock(); slots[id].n++; mu.Unlock() }) }", "own.o = last", "if own.o != nil && own.o.tm != nil { own.o.tm.Stop() }"},
	{"last = own", "own.o = last", "if r := own.o; r != nil { mu.Unlock(); r.mu.Lock(); mu.Lock(); x++; r.k++; r.mu.Unlock() }"},
	{"last = own", "own.o = last", "if r := own.o; r != nil { mu.Unlock(); select { case r.ch <- 1: case <-r.ch: }; mu.Lock(); x++ }"},
	{"owner = &slots[id]", "own.m[0] = owner", "if s := own.m[0]; s != nil { s.n++ }"},
	{"last = own", "if last != nil { last.o = own }", "if own.o != nil { own.k++ }"},
}

// ownerSource writes a program. Partial order refuses maps, channels and
// timers, so only the programs that need one have it.
func ownerSource(i, n int, setup, body string, fails int) string {
	made := ""
	for _, x := range [][2]string{{"ch <- own", "if id == 0 { ch = make(chan *record, n) }"}, {"r.ch", "own.ch = make(chan int, 1)"}, {"own.m[", "own.m = map[int]*spot{}"}} {
		if strings.Contains(body, x[0]) {
			made += "\t\t" + x[1] + "\n"
		}
	}
	return fmt.Sprintf(ownerScenario, i, n, setup, made, body, fails)
}

// TestLaneOwnerShapes runs each row with three and four workers.
func TestLaneOwnerShapes(t *testing.T) {
	var programs []string
	for _, row := range ownerSteps {
		for n := 3; n <= 4; n++ {
			if n == 4 && strings.Contains(row[2], "own.o.tm") {
				continue // the time adds many states
			}
			body := fmt.Sprintf("mu.Lock(); %s; mu.Unlock()\nmu.Lock(); %s; %s; mu.Unlock()\n", row[0], row[1], row[2])
			programs = append(programs, ownerSource(len(programs), n, "", body, 11))
		}
	}
	programs[0] = ownerHelpers + programs[0]
	if n := testLaneSources(t, programs, schedtest.ModelConfig{}); n[2] < 37 {
		t.Errorf("symmetry reduces %d of %d programs", n[2], len(programs))
	}
}

func ownerProgram(r *rand.Rand, i int) string {
	n := 2 + r.IntN(3)
	rows := [2][3]string{ownerSteps[r.IntN(len(ownerSteps))], ownerSteps[r.IntN(len(ownerSteps))]}
	var b strings.Builder
	if strings.Contains(rows[0][2]+rows[1][2], "own.o.tm") {
		n = 2 // the time adds many states
	}
	for k := range 5 - min(n, 3) {
		b.WriteString("\t\t\tmu.Lock()\n")
		for j := range 3 {
			if (j+k)%2 == 0 || r.IntN(3) == 0 {
				code := rows[r.IntN(2)][j]
				if r.IntN(5) == 0 {
					code = "if x == 0 { " + code + " }"
				}
				fmt.Fprintf(&b, "\t\t\t%s\n", code)
			}
		}
		b.WriteString("\t\t\tmu.Unlock()\n")
	}
	return ownerSource(i, n, ownerSetups[r.IntN(len(ownerSetups))], b.String(), r.IntN(16))
}

var laneOwnerRuns, laneOwnerFloor = 300, 220

// TestLaneOwners compares symmetry with the full search on such programs. The
// test of the symmetry may drop it for none of them, since it is right.
func TestLaneOwners(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	var programs []string
	for i := range laneOwnerRuns {
		programs = append(programs, ownerProgram(r, i))
	}
	programs[0] = ownerHelpers + programs[0]
	n := testLaneSources(t, programs, schedtest.ModelConfig{})
	if n[0] < laneOwnerRuns/20 || n[2] < laneOwnerFloor {
		t.Errorf("%d programs fail, and symmetry reduces %d of %d", n[0], n[2], n[1])
	}
}

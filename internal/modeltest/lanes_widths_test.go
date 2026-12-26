package modeltest

import (
	"fmt"
	"testing"

	"github.com/loov/schedtest"
)

// widthProgram combines the lanes with a loop that stores a struct of several
// words. An order of the lanes that differs shows in n or in sum.
const widthProgram = `
func s%d(s *schedtest.Scenario) {
	var both struct {
		first pair
		slots [3]int
	}
	var res, other outer
	slots := both.slots[:]
	n := 0
	for id := range worker(3) {
		s.Go("worker", func(a *schedtest.Actor) { slots[id] = 1 + a.Choose("value", 2) })
	}
	s.Go("reader", func(a *schedtest.Actor) {
		one, some := outer{1, pair{1, 1}}, pair{1, 1}
		sum := slots[0] + slots[1] + slots[2]
		for i := range slots {
			%s
		}
		if %s {
			panic("asymmetric")
		}
	    _, _, _ = one, some, n
	})
	_, _, _ = &res, &other, &both
	schedtest.Lanes(s, 0, slots)
}
`

// TestLaneFoldWidths stores several words in a loop that also reads one of them, or
// that goes through lanes that lie among them.
func TestLaneFoldWidths(t *testing.T) {
	var programs []string
	for _, code := range [][2]string{
		{"n += res.n; if slots[i] == 2 { res = one }", "sum == 2 && n == 0"},
		{"n += res.p.a; if slots[i] == 2 { res = one }", "sum == 2 && n == 0"},
		{"n += res.p.b; if slots[i] == 2 { res = one }", "sum == 2 && n == 0"},
		{"n += res.p.b; if slots[i] == 2 { res.p = some }", "sum == 2 && n == 0"},
		{"if slots[i] == 2 { res = one }; if slots[i] == 0 { res.p = pair{} }", "sum == 2 && res.p.b == 1"},
		{"n += slots[i]; if slots[i] == 2 { both = struct{ first pair; slots [3]int }{} }", "sum == 3 && n == 2"},
	} {
		programs = append(programs, fmt.Sprintf(widthProgram, len(programs), code[0], code[1]))
	}
	if n := testLaneSources(t, programs, schedtest.ModelConfig{}); n[1] > 0 || n[3] > 0 {
		t.Errorf("%d programs pass the full search, and the scan accepts %d", n[1], n[3])
	}
	programs = nil
	for _, code := range []string{
		"if slots[i] == 2 { res = one }",
		"if slots[i] == 2 { res.p = some }; n += res.n",
		"if slots[i] == 2 { res = one }; n += other.p.b",
		"if slots[i] == 2 { res.p = some }; if slots[i] == 1 { other.p = some }",
	} {
		programs = append(programs, fmt.Sprintf(widthProgram, len(programs), code, "sum+n > 99 || res.p.a > 1"))
	}
	if n := testLaneSources(t, programs, schedtest.ModelConfig{}); n[2] != len(programs) {
		t.Errorf("symmetry reduces %d of %d programs", n[2], len(programs))
	}
}

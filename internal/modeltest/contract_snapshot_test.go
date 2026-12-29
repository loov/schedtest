package modeltest

import (
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/loov/schedtest"
	"github.com/loov/schedtest/internal/modeltest/testdata/snapshotprogram"
)

// snapshotCase is a program with a function f that saves the value of a
// snapshot in a plain variable too and compares them with x == y.
type snapshotCase struct{ name, code, do string }

const snapshotDecls = `package snapshotprogram

import ("sync"; "sync/atomic"; "time")
import "github.com/loov/schedtest"

// Setup is on the line that it has in the file.
func Setup(s *schedtest.Scenario) {
	start, helper := make(chan int, 1), newCounter()
	s.Go("a", func(a *schedtest.Actor) { snapshotRun(a.Choose("case", COUNT), start, helper); a.Step("done") })
	s.Go("b", func(a *schedtest.Actor) { <-start; helper.mu.Lock(); helper.n++; helper.cond.Broadcast(); helper.mu.Unlock() })
}

type counter struct {
	mu   sync.Mutex
	cond *sync.Cond
	n    int
	pos  point
	all  []int
	ch   chan int
	wait time.Duration
	at   atomic.Int32
	ages map[string]int
}
type point struct{ x, y int }

func newCounter() *counter {
	c := &counter{n: 1, pos: point{1, 2}, all: []int{1, 2, 3}, ch: make(chan int, 1), wait: time.Second, ages: map[string]int{"a": 1}}
	c.cond = sync.NewCond(&c.mu)
	return c
}

func (c *counter) size() int { c.mu.Lock(); defer c.mu.Unlock(); return c.n }

func use(f func()) { f() }
func seq(yield func(int) bool) { _ = yield(1) && yield(2) }

var _ = use
`

var snapshotCases = []snapshotCase{
	{"counter", `
func f(c *counter, k int) {
	c.mu.Lock()
	x := c.n
	//schedtest:snapshot y = c.n
	c.n += k
	//schedtest:assert x == y && c.n == y+k
	c.mu.Unlock()
}`, "f(newCounter(), 2)"},
	{"function named old", `
func old(n int) int { return n + 100 }

func f(c *counter) {
	x := c.n + 100
	//schedtest:snapshot y = old(c.n)
	c.n++
	//schedtest:assert x == y && old(c.n) == y + 1
}`, "f(newCounter())"},
	{"goto", `
func f(c *counter) {
again:
	x := c.n
	//schedtest:snapshot y = c.n
	c.n++
	//schedtest:assert x == y && c.n == y + 1
	if c.n < 4 {
		goto again
	}
}`, "f(newCounter())"},
	{"fallthrough", `
func f(c *counter) {
	x := c.n
	//schedtest:snapshot y = c.n
	switch {
	case c.n > 0:
		c.n++
		fallthrough
	case c.n > 9:
		c.n++
		//schedtest:assert x == y && c.n == y + 2
	}
}`, "f(newCounter())"},
	{"type switch", `
func f(c *counter) {
	switch v := any(c).(type) {
	case *counter:
		x := v.n
		//schedtest:snapshot y = v.n
		c.n++
		//schedtest:assert x == y
	}
}`, "f(newCounter())"},
	{"true with another meaning", `
func f(c *counter) {
	true := false
	_ = true
	x := c.n
	//schedtest:snapshot y = c.n
	c.n++
	//schedtest:assert x == y && !true
}`, "f(newCounter())"},
	{"type of another package", `
func f(c *counter) {
	x := c.wait
	//schedtest:snapshot y = c.wait
	//schedtest:snapshot whole = int(c.wait / time.Second)
	c.wait++
	//schedtest:assert x == y && y == time.Second && whole == 1
}`, "f(newCounter())"},
	{"atomic", `
func f(c *counter) {
	x := c.at.Load()
	//schedtest:snapshot y = c.at.Load()
	c.at.Add(1)
	//schedtest:assert x == y && y == 0
}`, "f(newCounter())"},
	{"literal of a struct", `
func f(c *counter) {
	x := point{c.n, 2}
	//schedtest:snapshot y = point{c.n, 2}
	c.n++
	//schedtest:assert x == y && y == point{1, 2}
}`, "f(newCounter())"},
	{"map", `
func f(c *counter) {
	x := c.ages["a"]
	//schedtest:snapshot y = c.ages["a"]
	//schedtest:snapshot size = len(c.ages)
	delete(c.ages, "a")
	//schedtest:assert x == y && y == 1 && size == 1 && len(c.ages) == 0
}`, "f(newCounter())"},
	{"twice", `
func f(c *counter) {
	x := c.n
	//schedtest:snapshot first = c.n
	c.n++
	//schedtest:snapshot y = first
	//schedtest:snapshot second = c.n
	c.n++
	//schedtest:assert x == y && second == first+1
}`, "f(newCounter())"},
	{"loop", `
func f(c *counter) {
	for i := range 3 {
		x := c.n + i
		//schedtest:snapshot y = c.n + i
		c.n++
		//schedtest:assert x == y
	}
}`, "f(newCounter())"},
	{"loop with labels", `
func f(c *counter) {
outer:
	for i := 0; ; i++ {
		{
			x := c.n
			//schedtest:snapshot y = c.n
			for {
				c.n++
				//schedtest:assert x == y
				if i == 2 { break outer }
				continue outer
			}
		}
	}
}`, "f(newCounter())"},
	{"switch", `
func f(c *counter) {
	switch c.n {
	case 1:
		x := c.n
		//schedtest:snapshot y = c.n
		c.n++
		//schedtest:assert x == y
	default:
		//schedtest:snapshot y = c.n
		//schedtest:assert y > 9
	}
}`, "f(newCounter())"},
	{"end of a case", `
func f(c *counter) {
	switch c.n {
	case 1:
		x := c.n
		//schedtest:snapshot y = x
		//schedtest:assert x == y
	}
}`, "f(newCounter())"},
	{"lock state at the end of a case", `
func f(c *counter) {
	switch c.n {
	case 1:
		x, own := true, newCounter()
		own.mu.Lock()
		//schedtest:snapshot y = own.mu.Held()
		//schedtest:assert x == y && own.mu.Held()
	}
}`, "f(newCounter())"},
	{"select", `
func f(c *counter) {
	c.ch <- 7
	select {
	case x := <-c.ch:
		//schedtest:snapshot y = x
		x += c.n - 1
		//schedtest:assert x == y
	}
}`, "f(newCounter())"},
	{"literal", `
func f(c *counter) {
	x := c.n
	//schedtest:snapshot y = c.n
	c.n++
	use(func() {
		c.n++
		//schedtest:assert x == y
	})
}`, "f(newCounter())"},
	{"snapshot in a literal", `
func f(c *counter) {
	use(func() {
		x := c.n
		//schedtest:snapshot y = c.n
		c.n++
		defer func() {
			//schedtest:assert x == y
		}()
	})
}`, "f(newCounter())"},
	{"goroutine", `
func f(c *counter) {
	x := c.n
	//schedtest:snapshot y = c.n
	c.n++
	go func() {
		//schedtest:assert x == y
		c.ch <- 1
	}()
	<-c.ch
}`, "f(newCounter())"},
	{"literals of a loop", `
func f(c *counter) {
	var all []func()
	for range 3 {
		x := c.n
		//schedtest:snapshot y = c.n
		c.n++
		all = append(all, func() {
			//schedtest:assert x == y
		})
	}
	for _, f := range all { f() }
}`, "f(newCounter())"},
	{"range over a function", `
func f(c *counter) {
	x := c.n
	//schedtest:snapshot y = c.n
	for i := range seq {
		z := c.n
		//schedtest:snapshot w = c.n
		c.n += i
		//schedtest:assert x == y && w == z
	}
}`, "f(newCounter())"},
	{"generic function", `
func f[T int | string](v T, w T) {
	x := v
	//schedtest:snapshot y = v
	v = w
	//schedtest:assert x == y && v == w
}`, `f(1, 2); f("a", "b")`},
	{"generic method", `
type box[T comparable] struct{ v T; n int }
func (b *box[T]) f(w T) {
	x := b.n
	//schedtest:snapshot y = b.n
	b.v, b.n = w, b.n+1
	//schedtest:assert x == y
}`, "new(box[string]).f(\"a\")"},
	{"struct", `
func f(c *counter) {
	x := c.pos
	//schedtest:snapshot y = c.pos
	c.pos.x++
	//schedtest:assert x == y && y.x == c.pos.x - 1
}`, "f(newCounter())"},
	{"array", `
func f(all [2]point) {
	x := all
	//schedtest:snapshot y = all
	all[1].x++
	//schedtest:assert x == y
}`, "f([2]point{{1, 2}, {3, 4}})"},
	{"bool", `
func f(c *counter) {
	x := c.n > 0
	//schedtest:snapshot y = c.n > 0
	c.n = 0
	//schedtest:assert x == y
}`, "f(newCounter())"},
	{"string", `
func f(s string) {
	x := s
	//schedtest:snapshot y = s
	s += "b"
	//schedtest:assert x == y
}`, `f("a")`},
	{"constant", `
func f() {
	x := 1
	//schedtest:snapshot y = 1
	//schedtest:assert x == y
}`, "f()"},
	{"local type", `
func f(c *counter) {
	type num int
	x := num(c.n)
	//schedtest:snapshot y = num(c.n)
	c.n++
	//schedtest:assert x == y
}`, "f(newCounter())"},
	{"element of a slice", `
func f(c *counter) {
	x := c.all[1] + len(c.all)
	//schedtest:snapshot y = c.all[1] + len(c.all)
	c.all[1], c.all = 9, nil
	//schedtest:assert x == y
}`, "f(newCounter())"},
	{"helper that locks", `
func f(c *counter) {
	c.mu.Lock()
	x := c.n
	//schedtest:snapshot y = c.size()
	c.n++
	//schedtest:assert x == y
	c.mu.Unlock()
}`, "f(newCounter())"},
	{"lock state", `
func f(c *counter) {
	c.mu.Lock()
	x := true
	//schedtest:snapshot y = c.mu.Held() && c.mu.Locked()
	c.mu.Unlock()
	//schedtest:assert x == y && !c.mu.Held()
}`, "f(newCounter())"},
	{"wait", `
func f(c *counter, start chan int) {
	c.mu.Lock()
	before := c.n
	start <- 1
	for c.n == before { c.cond.Wait() }
	x := c.n
	//schedtest:snapshot y = c.n
	c.n += 3
	//schedtest:assert x == y && y == before+1
	c.mu.Unlock()
}`, "f(helper, start)"},
	{"name of a later inner variable", `
func f(c *counter) {
	x := c.n
	//schedtest:snapshot y = c.n
	c.n++
	//schedtest:assert x == y
	{
		y := "a"
		_ = y
	}
}`, "f(newCounter())"},
	{"name in two blocks", `
func f(c *counter) {
	if c.n > 0 {
		x := c.n
		//schedtest:snapshot y = c.n
		c.n++
		//schedtest:assert x == y
	}
	x := c.n
	//schedtest:snapshot y = c.n
	c.n++
	//schedtest:assert x == y
}`, "f(newCounter())"},
	{"name of a field", `
func f(c *counter) {
	x := c.n
	//schedtest:snapshot y = c.n
	c.pos = point{x: c.n, y: 5}
	c.n++
	//schedtest:assert x == y && c.pos.y == 5 && c.pos == point{x: y, y: 5}
}`, "f(newCounter())"},
	{"in the contract of a caller", `
func (c *counter) twice() int {
	x := 2 * c.all[0]
	//schedtest:snapshot y = 2 * c.all[0]
	//schedtest:assert x == y
	return x
}
//schedtest:requires c.twice() == 2
func f(c *counter) { c.twice() }`, "f(newCounter())"},
}

// snapshotPlain matches the declaration of a plain variable that a program
// compares a snapshot with. Go does not see the assert that uses it.
var snapshotPlain = regexp.MustCompile(`(?m)^(\s*)([xz])(?:, own)? := .*$`)

// snapshotConfig combines the programs together. A program declares f and
// perhaps a type or method of its own.
func snapshotConfig(shared bool, cases []snapshotCase) schedtest.ModelConfig {
	var src, calls strings.Builder
	for i, c := range cases {
		name := strings.NewReplacer("func f(", fmt.Sprintf("func f%d(", i), "func f[", fmt.Sprintf("func f%d[", i))
		src.WriteString(snapshotPlain.ReplaceAllString(name.Replace(c.code), "$0; _ = $2") + "\n")
		do := " " + c.do
		fmt.Fprintf(&calls, "case %d:\n%s\n", i, strings.ReplaceAll(do, " f(", fmt.Sprintf(" f%d(", i)))
	}
	text := strings.Replace(snapshotDecls, "COUNT", fmt.Sprint(len(cases)), 1) + src.String() + "func snapshotRun(i int, start chan int, helper *counter) {\nswitch i {\n" + calls.String() + "}\n}\n"
	return schedtest.ModelConfig{SharedMemory: shared, Overlay: map[string][]byte{"program.go": []byte(text)}}
}

// runProgram runs one case until the first actor is done. The other actors only
// go on while it waits.
func runProgram(m schedtest.Machine[schedtest.ModelState], number int) error {
	state := m.Initial
	for m.Check(state) == nil {
		actor, label, n := 0, "", 0
		for ; actor < m.Actors && n == 0; actor++ {
			label, n = m.Offer(state, actor)
		}
		if label == "done" {
			return nil
		}
		if n == 0 {
			return fmt.Errorf("f does not return")
		}
		choice := schedtest.Choice{Actor: actor - 1, Label: label}
		if label == "case" {
			choice.Variant = number
		}
		state = m.Resume(state, choice)
	}
	return m.Check(state)
}

// TestSnapshot compares snapshots with plain variables that get the same
// value. The same program with the opposite check has to fail.
func TestSnapshot(t *testing.T) {
	wrong := wrongSnapshots()
	for _, shared := range []bool{false, true} {
		right, err := snapshotConfig(shared, snapshotCases).Compile(snapshotprogram.Setup)
		if err != nil {
			t.Fatal(err)
		}
		wrong, err := snapshotConfig(shared, wrong).Compile(snapshotprogram.Setup)
		if err != nil {
			t.Fatal(err)
		}
		for i, c := range snapshotCases {
			if err := runProgram(right, i); err != nil {
				t.Errorf("%s: %v\n%s", c.name, err, c.code)
			}
			if err := runProgram(wrong, i); err == nil || !strings.Contains(err.Error(), "assert failed at program.go:") {
				t.Errorf("%s: want a failed assert, got %v\n%s", c.name, err, c.code)
			}
		}
	}
}

// TestSnapshotFailures checks the errors that Go or the interpreter finds. The
// first line of each program has the number 1.
func TestSnapshotFailures(t *testing.T) {
	snapshotFailurePrograms(func(name, want string, cfg schedtest.ModelConfig) {
		t.Run(name, func(t *testing.T) {
			m, err := cfg.Compile(snapshotprogram.Setup)
			if err == nil {
				err = runProgram(m, 0)
			}
			if err == nil || !strings.Contains(strings.ReplaceAll(err.Error(), "f0", "f"), want) {
				t.Errorf("want %q, got %v", want, err)
			}
		})
	})
}

func snapshotFailurePrograms(yield func(name, want string, cfg schedtest.ModelConfig)) {
	for _, tt := range []struct{ name, code, want string }{
		{"unused", `func f(c *counter) {
	//schedtest:snapshot y = c.n
}`, "program.go:2:23: declared and not used: y"},
		{"only used by an unused one", `func f(c *counter) {
	//schedtest:snapshot x = c.n
	//schedtest:snapshot y = x
}`, "program.go:3:23: declared and not used: y"},
		{"used after its block", `func f(c *counter) {
	{
		//schedtest:snapshot y = c.n
		//schedtest:assert y == 1
	}
	//schedtest:assert y == 1
}`, "program.go:6:21: undefined: y"},
		{"used in another case", `func f(c *counter) {
	switch c.n {
	case 1:
		//schedtest:snapshot y = c.n
		//schedtest:assert y == 1
	case 2:
		//schedtest:assert y == 1
	}
}`, "program.go:7:22: undefined: y"},
		{"used before", `func f(c *counter) {
	//schedtest:assert y == 1
	//schedtest:snapshot y = c.n
	//schedtest:assert y == 1
}`, "program.go:2:21: undefined: y"},
		{"old", `func f(c *counter) {
	//schedtest:assert old(c.n) == 1
}`, "program.go:2:21: undefined: old"},
		{"old in a snapshot", `func f(c *counter) {
	//schedtest:snapshot y = old(c.n)
	//schedtest:assert y == 1
}`, "program.go:2:27: undefined: old"},
		{"used in ensures", `//schedtest:ensures y == 1
func f(c *counter) {
	//schedtest:snapshot y = c.n
	//schedtest:assert y == 1
}`, "program.go:1:21: undefined: y"},
		{"goto over it", `func f(c *counter) {
	if c.n > 1 {
		goto end
	}
	//schedtest:snapshot y = c.n
	//schedtest:assert y == 1
end:
}`, "program.go:3:8: goto end jumps over variable declaration at line 5"},
		{"panic", `func f(c *counter) {
	c = nil
	//schedtest:snapshot y = c.n
	//schedtest:assert y == 1
}`, "program.go:3 f: runtime error: invalid memory address or nil pointer dereference"},
		{"panic that the program recovers", `func f(c *counter) {
	defer func() { recover() }()
	//schedtest:snapshot y = c.all[c.n+2]
	//schedtest:assert y == 1
}`, "program.go:3 f: runtime error: index out of range [3] with length 3"},
		{"write to shared state", `func (c *counter) more() int { c.n++; return c.n }
func f(c *counter) {
	//schedtest:snapshot y = c.more()
	//schedtest:assert y == 1
}`, "contract changed shared state"},
		{"receive", `func f(c *counter) {
	c.ch <- 1
	//schedtest:snapshot y = <-c.ch
	//schedtest:assert y == 1
}`, "program.go:3"},
	} {
		const first = "//line program.go:1:1\n"
		yield(tt.name, tt.want, snapshotConfig(false, []snapshotCase{{tt.name, first + tt.code, "f(newCounter())"}}))
	}
}

// TestSnapshotSteps checks that directives add no scheduling point, or with
// SharedMemory no more than the same checks in Go. The values are always the
// same, so that they do not tell states apart.
func TestSnapshotSteps(t *testing.T) {
	marked, written, plain := snapshotSteps()
	for _, shared := range []bool{false, true} {
		explore := func(code string) (states, steps int) {
			m, err := stepConfig(shared, code).Compile(snapshotprogram.Setup)
			if err != nil {
				t.Fatal(err)
			}
			got, err := m.Explore(schedtest.Options{})
			if err != nil {
				t.Fatal(err)
			}
			return got.States, got.Steps
		}
		states, steps := explore(marked)
		if shared {
			if most, _ := explore(written); states >= most {
				t.Errorf("%d states with directives, and %d with the same checks in Go", states, most)
			}
			continue
		}
		if wantStates, wantSteps := explore(plain); states != wantStates || steps != wantSteps {
			t.Errorf("%d states in %d steps with directives, want %d in %d", states, steps, wantStates, wantSteps)
		}
	}
}

func wrongSnapshots() []snapshotCase {
	var wrong []snapshotCase
	for _, c := range snapshotCases {
		wrong = append(wrong, snapshotCase{c.name, strings.Replace(c.code, "assert x ==", "assert x !=", 1), c.do})
	}
	return wrong
}

func snapshotSteps() (string, string, string) {
	const plain = `func f(c *counter) {
	c.n++
	c.n++
	use(func() {
		c.n++
	})
	for range seq {
		c.n++
	}
	c.mu.Lock()
	c.mu.Unlock()
}`
	marked := strings.NewReplacer(
		"{\n\tc.n++\n\tc.n++", "{\n\tc.n++\n\t//schedtest:snapshot y = c.n*0 + 1\n\t//schedtest:snapshot p = c.pos\n\tc.n++",
		"\t\tc.n++\n", "\t\tc.n++\n\t\t//schedtest:assert y == 1 && p.y == 2\n",
		"\tc.mu.Unlock()", "\t//schedtest:assert y == 1 && p == c.pos\n\tc.mu.Unlock()").Replace(plain)
	written := strings.NewReplacer(
		"//schedtest:snapshot y =", "y :=", "//schedtest:snapshot p =", "p :=",
		"//schedtest:assert y == 1 && p.y == 2", "if y != 1 || p.y != 2 { panic(1) }",
		"//schedtest:assert y == 1 && p == c.pos", "if y != 1 || p != c.pos { panic(1) }").Replace(marked)
	return marked, written, plain
}

func stepConfig(shared bool, code string) schedtest.ModelConfig {
	return snapshotConfig(shared, []snapshotCase{{"", code, "f(helper); start <- 1"}})
}

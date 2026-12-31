package modeltest

import (
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/loov/schedtest"
)

// readsProgram combines the lanes with a loop that reads memory other than with
// a plain load. An order of the lanes that differs shows in n.
const readsProgram = `
type readsLane%[1]d struct {
	n    int
	list [2]int
}

func s%[1]d(s *schedtest.Scenario) {
	var record struct {
		n    int
		list [2]int
	}
	slots, marks, recs := make([]int, 3), make([]byte, 3), make([]readsLane%[1]d, 3)
	seen, weights := make([]int, 1), []int{1, 5}
	buf, other, runes, words, args := make([]byte, 1), []byte{1}, make([]rune, 1), make([]string, 1), []any{0}
	list, index, errNo, start := &record.list, map[int]int{1: 1}, errors.New("no"), time.Time{}.Add(1)
	for id := range worker(3) {
		s.Go("worker", func(a *schedtest.Actor) { slots[id] = 1 + a.Choose("value", 2); recs[id].list[1] = slots[id] })
	}
	s.Go("reader", func(a *schedtest.Actor) {
		n, sum, set, local := 0, slots[0]+slots[1]+slots[2], []int{1, 7}, make([]byte, 1)
		for i := range slots {
			%[2]s
		}
		if %[3]s {
			panic("asymmetric")
		}
		_, _, _ = n, set, local
	})
	_, _, _, _, _, _, _, _, _, _, _, _, _ = marks, recs, seen, weights, buf, other, runes, words, args, list, index, errNo, start
	schedtest.Lanes(s, 0, slots)
	schedtest.Lanes(s, 0, marks)
	schedtest.Lanes(s, 0, recs)
}
`

// loopReads lists loops that read what an earlier iteration wrote. With one slot
// at 2, they add 3, 2 or 1 to n, depending on its position.
var loopReads = []string{
	"if slots[i] == 2 { seen[0] = 2 }; if slices.Contains(seen, 2) { n++ }",
	"if slots[i] == 2 { seen[0] = 2 }; x := seen[:1]; if slices.Contains(x, 2) { n++ }",
	"if slots[i] == 2 { seen[0] = 2 }; x := slices.Contains(seen, 2); if x { n++ }",
	"if slots[i] == 2 { seen[0] = 2 }; if func() bool { return slices.Contains(seen, 2) }() { n++ }",
	"if slots[i] == 2 { list[1] = 2 }; if slices.Contains(list[:], 2) { n++ }",
	"if slots[i] == 2 { list[1] = 2 }; if slices.Contains(record.list[1:], 2) { n++ }",
	"if slots[i] == 2 { record.list = [2]int{2, 2} }; if slices.Contains(list[:1], 2) { n++ }",
	"if slots[i] == 2 { buf[0] = 'x' }; if string(buf) == \"x\" { n++ }",
	"if slots[i] == 2 { buf[0] = 'x' }; x := buf[:]; if string(x) == \"x\" { n++ }",
	"if slots[i] == 2 { local[0] = 'x' }; if string(local) == \"x\" { n++ }",
	"if slots[i] == 2 { runes[0] = 'x' }; if string(runes) == \"x\" { n++ }",
	"if slots[i] == 2 { words[0] = \"x\" }; if slices.Contains(words, \"x\") { n++ }",
	"if slots[i] == 2 { words[0] = \"x\" }; if strings.Join(words, \"\") == \"x\" { n++ }",
	"if slots[i] == 2 { args[0] = 2 }; if fmt.Sprint(args...) == \"2\" { n++ }",
	"if slots[i] == 2 { args[0] = 2 }; if fmt.Sprintf(\"%d\", args...) == \"2\" { n++ }",
	"if slots[i] == 2 { args[0] = 2 }; if fmt.Sprintln(args...) == \"2\\n\" { n++ }",
}

// laneReads lists loops that read the lanes that earlier iterations changed, and
// two conditions of which one holds only for the first order of the lanes and
// the other one only for the last.
var laneReads = [][3]string{
	{"if slices.Contains(slots, 2) { n += slots[i] }; slots[i] = 3", "sum == 3 && n == 2", "sum == 3 && n == 3"},
	{"if slices.Contains(slots[:], 3) { n += slots[i] }; slots[i] = 3", "sum == 2 && n == 0", "sum == 2 && n == 2"},
	{"if string(marks) == \"\\x00\\x00\\x00\" { n += slots[i] }; marks[i] = 1", "sum == 2 && n == 0", "sum == 2 && n == 2"},
	{"if fmt.Sprint(string(marks)) == \"\\x00\\x00\\x00\" { n += slots[i] }; marks[i] = 1", "sum == 2 && n == 0", "sum == 2 && n == 2"},
}

// TestLaneLoopReads reads memory with a call or a conversion in a loop that
// changes it.
func TestLaneLoopReads(t *testing.T) {
	var programs []string
	add := func(loop, check string) {
		programs = append(programs, fmt.Sprintf(readsProgram, len(programs), loop, check))
	}
	for _, loop := range loopReads {
		add(loop, "sum == 2 && n == 1")
		add(loop, "sum == 2 && n == 3")
	}
	for _, loop := range laneReads {
		add(loop[0], loop[1])
		add(loop[0], loop[2])
	}
	if n := testLaneSources(t, programs, schedtest.ModelConfig{}); n[1] > 0 || n[3] > 0 {
		t.Errorf("%d of %d programs pass the full search, and the scan accepts %d", n[1], len(programs), n[3])
	}
}

// fairReads lists loops that read other memory than they change.
var fairReads = []string{
	"if slices.Contains(weights, slots[i]) { n++ }",
	"if slices.Contains(slots, 2) { n += slots[i] }",
	"if string(buf) == \"x\" { n += slots[i] }",
	"if slots[i] == 2 { seen[0] = 2 }; if slices.Contains(weights, slots[i]) { n++ }",
	"if slots[i] == 2 { seen[0] = 2 }; if slices.Contains(set, slots[i]) { n++ }",
	"if slots[i] == 2 { list[0] = 2 }; if slices.Contains(weights[1:], slots[i]) { n++ }",
	"if slots[i] == 2 { buf[0] = 'x' }; if string(other) == \"x\" { n++ }",
	"if slots[i] == 2 { local[0] = 'x' }; if string(buf) == \"x\" { n++ }",
	"if slots[i] == 2 { seen[0] = 2 }; if fmt.Sprint(slots[i]) == \"1\" { n++ }",
	"if slots[i] == 2 { seen[0] = 2 }; if fmt.Sprintf(\"%d %s\", slots[i], \"x\") == \"1 x\" { n++ }",
	"if slots[i] == 2 { seen[0] = 2 }; if fmt.Sprint(errNo, slots[i]) == \"1\" { n++ }",
	"if slots[i] == 2 { seen[0] = 2 }; if slices.Contains(strings.Fields(strconv.Itoa(slots[i])), \"1\") { n++ }",
	"if slots[i] == 2 { seen[0] = 2 }; if slices.Contains(strings.Split(strconv.Itoa(slots[i]), \",\"), \"1\") { n++ }",
	"if slots[i] == 2 { seen[0] = 2 }; if slices.Contains(strings.SplitN(\"0,1\", \",\", slots[i]), \"1\") { n++ }",
	"if slots[i] == 2 { seen[0] = 2 }; if strings.ToUpper(strconv.FormatBool(slots[i] == 1)) == \"TRUE\" { n++ }",
	"if slots[i] == 2 { seen[0] = 2 }; if strings.HasPrefix(strconv.Itoa(slots[i]), \"1\") { n++ }",
	"if slots[i] == 2 { seen[0] = 2 }; if start.After(time.Time{}) { n++ }",
	"if slots[i] == 2 { seen[0] = 2 }; n += index[slots[i]]",
	"if slots[i] == 2 { seen[0] = 2 }; if any(slots[i]) == any(1) { n++ }",
	"if slices.Contains(weights, slots[i]) { n++ }; slots[i] = 3",
	"if slices.Contains(set, slots[i]) { n++ }; slots[i] = 3",
	"if string(buf) == \"x\" { n++ }; marks[i] = 1",
	"if fmt.Sprint(slots[i]) == \"1\" { n++ }; slots[i] = 3",
	"if slices.Contains(recs[i].list[:], 1) { n++ }; recs[i].n = 1",
	"recs[i].list[0] = 1; if slices.Contains(recs[i].list[:], 2) { n++ }",
}

// TestLaneFairReads checks that a loop can read what it does not change.
func TestLaneFairReads(t *testing.T) {
	var programs []string
	for _, loop := range fairReads {
		programs = append(programs, fmt.Sprintf(readsProgram, len(programs), loop, "sum+n > 99"))
	}
	if n := testLaneSources(t, programs, schedtest.ModelConfig{}); n[2] != len(programs) {
		t.Errorf("symmetry reduces %d of %d programs", n[2], len(programs))
	}
}

// The scan has no length bound for text loaded from a slice. It cannot
// assume that the result will fit the model when reordering the loop.
func TestLaneUnboundedText(t *testing.T) {
	var programs []string
	for _, read := range []string{
		`slices.Contains(strings.Fields(words[0]), "1")`,
		`slices.Contains(strings.SplitN(words[0], ",", slots[i]), "1")`,
		`strings.ToUpper(words[0]) == "A"`,
	} {
		loop := "if slots[i] == 2 { seen[0] = 2 }; if " + read + " { n++ }"
		programs = append(programs, fmt.Sprintf(readsProgram, len(programs), loop, "sum+n > 99"))
	}
	if n := testLaneSources(t, programs, schedtest.ModelConfig{}); n[1] != len(programs) || n[2] != 0 {
		t.Errorf("%d programs pass, symmetry reduces %d with unbounded text", n[1], n[2])
	}
}

// loop returns a loop that writes to one variable and reads one with a call or a
// conversion, which can be the same.
func (r laneSource) loop() string {
	type kind struct {
		vars        []string // slices, of which a write sets the first element
		value, read string
	}
	kinds := []kind{
		{[]string{"seen", "list[:]", "record.list[:]", "record.list[1:]", "weights", "set", "seen[:1]"}, "2", "slices.Contains(X, 2)"},
		{[]string{"buf", "other", "local", "buf[:]"}, "'x'", "string(X) == \"x\""},
		{[]string{"runes", "runes[:]"}, "'x'", "string(X) == \"x\""},
		{[]string{"words", "words[:1]"}, "\"x\"", "slices.Contains(X, \"x\")"},
		{[]string{"args", "args[:1]"}, "2", r.pick("fmt.Sprint(X...) == \"2\"", "fmt.Sprintf(\"%d\", X...) == \"2\"", "fmt.Sprintln(X...) == \"2\\n\"")},
	}
	to, from := kinds[r.IntN(len(kinds))], kinds[r.IntN(len(kinds))]
	if r.IntN(3) > 0 {
		from = to
	}
	write := r.pick("if slots[i] == 2 { W }", "if slots[i] == 2 { W }", "if slots[i] > 0 { W }", "W", "")
	write = strings.ReplaceAll(write, "W", "("+r.pick(to.vars...)+")[0] = "+to.value)
	read := strings.ReplaceAll(r.pick("if R { n++ }", "if R { n++ }", "if R { n += slots[i] }", "x := R; if x { n++ }", "if !(R) { n += slots[i] }", "if R && slots[i] == 1 { n++ }"),
		"R", strings.ReplaceAll(from.read, "X", r.pick(from.vars...)))
	change := r.pick("", "", "", "marks[i] = 1", "slots[i] = 3", "if string(marks) == \"\\x00\\x00\\x00\" { n += slots[i] }; marks[i] = 1", "if slices.Contains(slots, 2) { n++ }; slots[i] = 3")
	if r.IntN(4) == 0 {
		return "_ = i; " + read + "; " + write + "; " + change
	}
	return "_ = i; " + write + "; " + read + "; " + change
}

// TestLaneRandomReads writes programs with random loops of this kind.
func TestLaneRandomReads(t *testing.T) {
	r := laneSource{rand.New(rand.NewPCG(7, 8)), 3}
	var programs []string
	for i := range laneSourceRuns {
		check := fmt.Sprintf("sum == %d && n == %d", 2+r.IntN(2), r.IntN(4))
		if r.IntN(2) == 0 {
			check = "sum+n > 99"
		}
		programs = append(programs, fmt.Sprintf(readsProgram, i, r.loop(), check))
	}
	if n := testLaneSources(t, programs, schedtest.ModelConfig{}); n[0] < laneSourceRuns/5 || n[2] < laneSourceRuns/5 || n[3] > 0 {
		t.Errorf("%d programs fail, symmetry reduces %d of %d, and the scan accepts %d that it should not", n[0], n[2], n[1], n[3])
	}
}

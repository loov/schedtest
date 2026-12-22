package modeltest

import (
	"fmt"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// laneSource writes random expressions over the index of a worker.
type laneSource struct{ *rand.Rand }

func (r laneSource) pick(options ...string) string { return options[r.IntN(len(options))] }

// index returns a number computed from the index, or a constant.
func (r laneSource) index(depth int) string {
	n := 11
	if depth > 1 {
		n = 5
	}
	switch k := r.IntN(n); k {
	case 0, 1, 2:
		return "int(id)"
	case 3:
		return strconv.Itoa(r.IntN(3))
	case 4:
		return "a.Index()"
	case 5:
		return "(" + r.index(depth+1) + "+1)%3"
	case 6:
		return r.index(depth+1) + "/2"
	case 7:
		return "(2-" + r.index(depth+1) + ")"
	case 8:
		return "func(i int) int { return " + r.pick("i", "i/2", "(i+1)%3") + " }(" + r.index(depth+1) + ")"
	case 9:
		return "int(own())"
	default:
		return "clamp(" + r.index(depth+1) + ")"
	}
}

func (r laneSource) compare() string { return r.pick("==", "<", ">=") }

// visit returns a call of a function that loops over the slots and returns a
// number.
func (r laneSource) visit(skip string) string {
	step := r.pick("n += slots[i]", "n += slots[i]", "n = max(n, slots[i])", "if slots[i] > 0 { n++ }", "n = 2*n + slots[i]", "n = slots[i]",
		"if slots[i] > 0 { n = i }", "if (slots[i] > 0) != (i == 1) { n++ }", "if slots[i] > 0 && i == 0 { n++ }", "n += slots[i] * i")
	var loop string
	switch r.IntN(6) {
	case 0:
		loop = "for i := 0; i < len(slots); i++ { SKIP STEP }"
	case 1: // a captured counter
		loop = "i := 0; next := func() { i++ }; for i < len(slots) { STEP; next() }"
	case 2:
		loop = "for i := range slots { SKIP if slots[i] > 0 { break }; n++ }"
	case 3:
		loop = "func() { defer func() { _ = recover() }(); for i := range slots { SKIP if slots[i] > 0 { panic(1) }; n++ } }()"
	default:
		loop = "for i := range slots { SKIP STEP }"
	}
	loop = strings.NewReplacer("SKIP", skip, "STEP", step).Replace(loop)
	return "func() int { n := 0; " + loop + "; return n }()"
}

// worker returns a condition that a worker checks in one step.
func (r laneSource) worker() string {
	switch r.IntN(15) {
	case 14:
		return "func() bool { for i := range slots { " + r.pick("if i == int(id) { break };", "if i == int(id) { continue };", "if i != int(id) { continue };", "") +
			" if slots[i] " + r.compare() + " 0 { return " + r.pick("true", "true", "i == 1", "slots[id] > 0") + " } }; return false }()"
	case 0:
		return r.index(0) + " " + r.compare() + " " + r.index(0)
	case 1:
		return "weights[" + r.index(0) + "] == " + r.pick("0", "2", "5")
	case 2:
		return "slots[" + r.index(0) + "] " + r.compare() + " " + r.pick("0", "1")
	case 3:
		return "len(slots[" + r.index(0) + ":]) == 1"
	case 4:
		return "id == last"
	case 5:
		return "id == worker(len(slots)-" + r.pick("1", "2") + ")"
	case 6:
		return "slots[" + r.index(0) + "] " + r.compare() + " slots[" + r.index(0) + "]"
	case 7:
		return "find(slots, id)"
	case 8:
		return "heavy(weights, " + r.index(0) + ")"
	case 9:
		return "slots[id] > 0"
	case 10:
		return "first()"
	case 11:
		return "at(slots, " + r.index(0) + ") > 0"
	case 12:
		return r.visit(r.pick("if i == int(id) { continue };", "if worker(i) != id { continue };", "if worker(i) == id { break };")) + " " + r.compare() + " 1"
	default:
		return "seen " + r.compare() + " " + r.pick("0", "1", "2")
	}
}

// reader returns what a reader keeps over a step and what it checks then. It
// looks at the position it kept, or treats all slots alike in both steps.
func (r laneSource) reader() (keep, check string) {
	i := strconv.Itoa(r.IntN(3))
	fair := "sum(slots) " + r.compare() + " " + r.pick("1", "2", "3")
	switch r.IntN(7) {
	case 0:
		keep = "slots[" + i + "]"
	case 1:
		keep = "at(slots, " + i + ")"
	case 2:
		keep = "func() int { x := 0; if slots[" + i + "] > 0 { x = 1 }; return x }()"
	case 3:
		keep = "func() int { x, i := 0, 0; next := func() { i++ }; for i < 3 { if i == " + i + " { x = slots[i] }; next() }; return x }()"
	case 4:
		return "sum(slots)", fair
	default:
		return r.visit(""), fair
	}
	return keep, "slots[" + i + "] > 0 && slots[" + strconv.Itoa((int(i[0]-'0')+1)%3) + "] == 0"
}

// fair returns a condition that is false for every worker and that symmetry
// has to accept.
func (r laneSource) fair() string {
	own := r.pick("int(id)", "a.Index()", "int(own())", "func(i int) int { return i }(int(id))", "(int(id)+3)%3")
	switch r.IntN(6) {
	case 0:
		return own + " >= len(slots)"
	case 1:
		return "a.Index() != " + own
	case 2:
		return "slots[" + own + "] > 1"
	case 3:
		return "at(slots, " + own + ") < 1"
	case 4:
		return "slots[" + own + " : " + own + "+1 : " + own + "+1][0] < 1"
	default:
		return "func() int { n := 0; for i := range slots { if i != " + own + " { n += slots[i] } }; return n }() > 2"
	}
}

func (r laneSource) scenario(i int) string {
	keep, check := "0", r.worker()
	if r.IntN(3) == 0 {
		check = "(" + check + ") " + r.pick("&&", "||") + " (" + r.worker() + ")"
	}
	if strings.Contains(check, "seen") {
		keep = r.pick("slots[id]", "at(slots, "+r.index(0)+")", "sum(slots)", r.visit("if i == int(id) { continue };"))
	}
	seen, later := "0", "false"
	switch r.IntN(4) {
	case 0:
		keep, check = "0", "false"
		seen, later = r.reader()
	case 1:
		keep, check = "slots[id]", "seen > 1 || "+r.fair()
		seen, later = "sum(slots)", "sum(slots) > 3"
	}
	return fmt.Sprintf(laneScenario, i, keep, check, seen, later)
}

const laneScenario = `
func s%d(s *schedtest.Scenario) {
	var mu sync.Mutex
	slots, weights, last := make([]int, 3), []int{0, 2, 5}, worker(2)
	done := 0
	for id := range worker(3) {
		own := func() worker { return id }
		first := func() bool { return id == 0 }
		s.Go("worker", func(a *schedtest.Actor) {
			mu.Lock()
			done++
			order := done
			slots[id]++
			seen := %s
			mu.Unlock()
			a.Step("pause")
			if (%s) && order == 1 {
				panic("asymmetric")
			}
			_ = seen
		})
		_, _ = own, first
	}
	s.Go("reader", func(a *schedtest.Actor) {
		mu.Lock()
		seen := %s
		mu.Unlock()
		a.Step("pause")
		mu.Lock()
		if seen == 0 && (%s) {
			panic("asymmetric")
		}
		mu.Unlock()
	})
	_, _ = weights, last
	schedtest.Lanes(s, 0, slots)
}
`

const laneSources = `package probe

import (
	"strings"
	"sync"
	"testing"

	"github.com/loov/schedtest"
)

type worker int

func clamp(i int) int            { return min(i, 2) }
func heavy(w []int, i int) bool  { return w[i] == 2 }
func at(slots []int, i int) int  { return slots[i] }
func sum(slots []int) (n int) {
	for _, v := range slots {
		n += v
	}
	return n
}
func find(slots []int, id worker) bool {
	for i := range slots {
		if worker(i) == id && i == len(slots)-1 {
			return true
		}
	}
	return false
}

func TestSources(t *testing.T) {
	correct, accepted, failing := 0, 0, 0
	for i, setup := range all {
		m, err := schedtest.Compile(setup)
		if err != nil {
			t.Fatal(i, err)
		}
		want, full := m.Explore(schedtest.Options{})
		if full != nil && !strings.Contains(full.Error(), "asymmetric") {
			continue // an index out of range
		}
		got, err := m.Explore(schedtest.Options{Symmetry: true})
		refused := err != nil && strings.Contains(err.Error(), "symmetry unavailable")
		if !refused && (err == nil) != (full == nil) {
			t.Errorf("program %d: %v\nfull search: %v", i, err, full)
		}
		if refused && full == nil {
			t.Log(i, err) // correct but refused
		}
		switch {
		case full != nil:
			failing++
		case !refused && got.States < want.States:
			accepted++
			correct++
		default:
			correct++
		}
	}
	t.Logf("%d fail, %d pass, symmetry reduces %d", failing, correct, accepted)
}
`

// laneSourceRuns is the number of programs that TestLaneSources writes, and
// laneSourceFloor how many of them symmetry has to reduce.
var laneSourceRuns, laneSourceFloor = 300, 70

// TestLaneSources writes programs with random uses of the index and of what a
// reader keeps. Symmetry has to find every failure that the full search finds,
// or be unavailable. It also has to reduce enough of the correct programs, so
// that refusing more is no way to pass.
func TestLaneSources(t *testing.T) {
	r := laneSource{rand.New(rand.NewPCG(1, 2))}
	src, list := laneSources, "\nvar all = []func(*schedtest.Scenario){\n"
	for i := range laneSourceRuns {
		src += r.scenario(i)
		list += fmt.Sprintf("s%d,\n", i)
	}
	src += list + "}\n"
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	sums, err := os.ReadFile("../../go.sum")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	mod := fmt.Sprintf("module probe\n\ngo 1.26.0\nrequire github.com/loov/schedtest v0.0.0\nreplace github.com/loov/schedtest => %q\n", root)
	for path, data := range map[string]string{"go.mod": mod, "go.sum": string(sums), "probe_test.go": src} {
		if err := os.WriteFile(filepath.Join(dir, path), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command("go", "test", "-mod=mod", "-vet=off", "-count=1", "-v", ".")
	cmd.Dir = dir
	data, err := cmd.CombinedOutput()
	if err != nil {
		for _, m := range regexp.MustCompile(`program (\d+):`).FindAllSubmatch(data, 3) {
			_, body, _ := strings.Cut(src, fmt.Sprintf("func s%s(", m[1]))
			body, _, _ = strings.Cut(body, "\n}\n")
			t.Logf("func s%s(%s\n}", m[1], body)
		}
		t.Fatalf("%v\n%s", err, data)
	}
	found := regexp.MustCompile(`(\d+) fail, (\d+) pass, symmetry reduces (\d+)`).FindSubmatch(data)
	if found == nil {
		t.Fatalf("no result:\n%s", data)
	}
	if reduced, _ := strconv.Atoi(string(found[3])); reduced < laneSourceFloor {
		t.Errorf("%s, want at least %d", found[0], laneSourceFloor)
	}
	t.Logf("%s", data)
}

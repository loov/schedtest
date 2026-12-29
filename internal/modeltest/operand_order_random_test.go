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

// orderSource holds the state that the random statements read and change.
const orderSource = `package probe

import (
	"errors"
	"strings"
	"testing"

	"github.com/loov/schedtest"
)

type pair struct{ x, y int }

func (p pair) get(int) int { return p.x }

type getter interface{ get(int) int }

type node struct {
	n, k int
	a    []int
	arr  [2]int
	next *node
	st   pair
	i    any
	g    getter
	f    func(int) int
	m    map[int]int
	mp   map[pair]int
	s    string
	b    []byte
	log  int
}

func fresh() *node {
	return &node{n: 1, a: []int{2, 3}, arr: [2]int{4, 5}, next: &node{n: 6, a: []int{7, 8}, st: pair{9, 10}},
		st: pair{11, 12}, i: 13, g: pair{14, 15}, f: func(x int) int { return x + 16 },
		m: map[int]int{0: 17, 1: 18}, mp: map[pair]int{{0, 0}: 19}, s: "ab", b: []byte("cd")}
}

func (o *node) set(what, x int) int {
	o.log = o.log*7%%1000003 + what + x
	switch what {
	case 0:
		o.n = x
	case 1:
		o.k = x
	case 2:
		o.a[x&1] = x
	case 3:
		o.a = []int{x, x + 1}
	case 4:
		o.arr[x&1] = x
	case 5:
		o.next = &node{n: x, a: []int{x, x}, st: pair{x, x}}
	case 6:
		o.next.n = x
	case 7:
		o.st = pair{x, x + 1}
	case 8:
		o.i = x
	case 9:
		o.g = pair{x, x}
	case 10:
		o.f = func(y int) int { return x - y }
	case 11:
		o.m[x&1] = x
	case 12:
		o.s = string([]byte{'a' + byte(x&7), 'b'})
	case 13:
		o.b[x&1] = 'a' + byte(x&7)
	}
	return x + 1
}

func (o *node) ptr(x int) *node { o.log += x; return o }
func (o *node) row(x int) [2]int { o.log += x; return [2]int{x, x + 1} }
func (o *node) send(x int) chan int {
	c := make(chan int, 1)
	o.set(x&7, x)
	c <- x
	return c
}
// observation records every value the generator can change. Both maps
// have two possible keys and the two possible functions are affine.
type observation struct {
	x, log, n, k, i int
	a, arr, nextA, f [2]int
	nextN int
	st, nextSt, g pair
	m, mp [2]int
	hasM, hasMP [2]bool
	s, b string
}

func (o *node) observe(x int) observation {
	v := observation{
		x: x, log: o.log, n: o.n, k: o.k, i: o.i.(int),
		a: [2]int{o.a[0], o.a[1]}, arr: o.arr, st: o.st, g: o.g.(pair),
		nextN: o.next.n, nextA: [2]int{o.next.a[0], o.next.a[1]}, nextSt: o.next.st,
		f: [2]int{o.f(0), o.f(1)}, s: o.s, b: string(o.b),
	}
	for i := range 2 {
		v.m[i], v.hasM[i] = o.m[i]
		v.mp[i], v.hasMP[i] = o.mp[pair{i, 0}]
	}
	return v
}

func TestObservation(t *testing.T) {
	o := fresh()
	want := o.observe(0)
	o.mp[pair{}]++
	if o.observe(0) == want { t.Error("missed map overwrite") }
	o = fresh()
	o.next.st.y++
	if o.observe(0) == want { t.Error("missed nested field") }
	o = fresh()
	o.mp[pair{1, 0}] = 0
	if o.observe(0) == want { t.Error("missed inserted zero") }
}
func first(x, y int) int { return x*3 + y }
func last(xs ...int) int  { return xs[0]*5 + xs[len(xs)-1] }
func num(b bool) int {
	if b {
		return 1
	}
	return 0
}
func apply(x any, y int) int {
	switch x := x.(type) {
	case int:
		return x + y
	case pair:
		return x.x - y
	}
	return 0
}

const programs = %d

func TestSources(t *testing.T) { schedtest.Run(t,checkSources) }
func checkSources(t *testing.T) {
	bad, open := 0, 0
	for i, setup := range setups {
		want := native[i]()
		m, err := schedtest.CompileCase(want, setup)
		if err == nil {
			_, err = m.Explore(schedtest.Options{})
		}
		var limit schedtest.Limitation
		if errors.As(err, &limit) && strings.Contains(err.Error(), "assign the operand to a variable first") {
			open++
		} else if err != nil {
			bad++
			t.Errorf("program %%d: %%v", i, err)
		}
	}
	t.Logf("%%d of %%d programs open", open, len(setups))
}
`

// orderProgram writes random statements whose operands change each other.
type orderProgram struct{ *rand.Rand }

// number returns an integer expression with at most depth nested levels.
func (r orderProgram) number(depth int) string {
	n := func() string { return r.number(depth - 1) }
	b := func() string { return r.condition(depth - 1) }
	if depth <= 0 || r.IntN(3) == 0 {
		return []string{
			"o.n", "o.k", "x", "o.a[0]", "o.a[o.k&1]", "o.arr[x&1]", "o.arr[1]", "o.next.n", "o.next.a[1]", "o.st.x",
			"o.next.st.y", "o.i.(int)", "o.m[0]", "o.m[o.k&1]", "len(o.s)", "int(o.s[0])", "int(o.b[1])", "len(string(o.b))",
			"len(o.a[o.k&1:])", strconv.Itoa(r.IntN(9)),
		}[r.IntN(20)]
	}
	switch r.IntN(24) {
	case 0, 1, 2, 3, 4:
		return fmt.Sprintf("o.set(%d, %s)", r.IntN(14), n())
	case 5, 6:
		return fmt.Sprintf("(%s %s %s)", n(), []string{"+", "-", "*", "^"}[r.IntN(4)], n())
	case 7:
		return fmt.Sprintf("first(%s, %s)", n(), n())
	case 8:
		return fmt.Sprintf("last(%s, %s, %s)", n(), n(), n())
	case 9:
		return fmt.Sprintf("[]int{%s, %s}[%s&1]", n(), n(), n())
	case 10:
		return fmt.Sprintf("[2]int{%s, %s}[%s&1]", n(), n(), n())
	case 11:
		return fmt.Sprintf("pair{%s, %s}.y", n(), n())
	case 12:
		return fmt.Sprintf("func() int { x = %s; return x + 1 }()", n())
	case 13:
		return fmt.Sprintf("o.f(%s)", n())
	case 14:
		return fmt.Sprintf("<-o.send(%s)", n())
	case 15:
		return fmt.Sprintf("num(%s)", b())
	case 16:
		return fmt.Sprintf("o.st.get(%s)", n())
	case 17:
		return fmt.Sprintf("o.g.get(%s)", n())
	case 18:
		return fmt.Sprintf("o.ptr(%s).a[%s&1]", n(), n())
	case 19:
		return fmt.Sprintf("o.row(%s)[%s&1]", n(), n())
	case 20:
		return fmt.Sprintf("apply(%s, %s)", []string{"o.st", "o.i", "any(" + n() + ")", "pair{" + n() + ", 1}"}[r.IntN(4)], n())
	case 21:
		return fmt.Sprintf("(len(o.a[%s&1:%s&1+1]) + len(o.s[%s&1:]))", "0*"+n(), n(), n())
	case 22:
		return fmt.Sprintf("append(o.a[:1:1], %s, %s)[%s&1]", n(), n(), n())
	}
	return fmt.Sprintf("map[int]int{%s & 1: %s, 2: %s}[2]", n(), n(), n())
}

func (r orderProgram) condition(depth int) string {
	n := func() string { return r.number(depth) }
	switch r.IntN(7) {
	case 0:
		return fmt.Sprintf("(%s && %s)", r.condition(depth-1), r.condition(depth-1))
	case 1:
		return fmt.Sprintf("(%s || %s)", r.condition(depth-1), r.condition(depth-1))
	case 2:
		return "!" + r.condition(depth-1)
	case 3:
		return fmt.Sprintf("(o.st == pair{%s, %s})", n(), n())
	case 4:
		return fmt.Sprintf("(o.i == any(%s))", n())
	}
	return fmt.Sprintf("(%s %s %s)", n(), []string{"==", "<", "!="}[r.IntN(3)], n())
}

func (r orderProgram) statement() string {
	n := func() string { return r.number(2) }
	switch r.IntN(16) {
	case 0:
		return fmt.Sprintf("x = %s", n())
	case 1:
		return fmt.Sprintf("x, o.n = %s, %s", n(), n())
	case 2:
		return fmt.Sprintf("o.a[%s&1] = %s", n(), n())
	case 3:
		return fmt.Sprintf("o.a[o.k&1], o.arr[%s&1] = %s, %s", n(), n(), n())
	case 4:
		return fmt.Sprintf("o.next.n = %s", n())
	case 5:
		return fmt.Sprintf("o.next.st = pair{%s, %s}", n(), n())
	case 6:
		return fmt.Sprintf("o.m[%s&1] = %s", n(), n())
	case 7:
		return fmt.Sprintf("o.a[%s&1] += %s", n(), n())
	case 8:
		return fmt.Sprintf("x += %s", n())
	case 9:
		return fmt.Sprintf("if (%s) { o.set(%d, 3) }", r.condition(2), r.IntN(14))
	case 10:
		return fmt.Sprintf("switch (%s & 1) { case %s & 1: o.log++; case %s: o.log += 2 }", n(), n(), n())
	case 11:
		return fmt.Sprintf("o.a = append(o.a, %s, %s)[:2]", n(), n())
	case 12:
		return fmt.Sprintf("x, o.k = func() (int, int) { return %s, %s }()", n(), n())
	case 13:
		return fmt.Sprintf("p := &pair{%s, %s}; o.n += p.x", n(), n())
	case 14:
		return fmt.Sprintf("o.mp[pair{%s & 1, 0}] = %s", n(), n())
	}
	return fmt.Sprintf("func() { defer func(y, z int) { o.log += y*2 + z }(%s, %s) }()", n(), n())
}

func orderSeed(value string) (uint64, error) {
	if value == "" {
		return 1, nil
	}
	return strconv.ParseUint(value, 10, 64)
}

func TestOrderSeed(t *testing.T) {
	for _, tc := range []struct {
		text    string
		want    uint64
		invalid bool
	}{
		{"", 1, false}, {"0", 0, false}, {"42", 42, false}, {"oops", 0, true}, {"18446744073709551616", 0, true},
	} {
		seed, err := orderSeed(tc.text)
		if (err != nil) != tc.invalid || err == nil && seed != tc.want {
			t.Errorf("%q: got %d, %v", tc.text, seed, err)
		}
	}
}

// TestRandomOperandOrder runs random statements as compiled code and in the
// model. The model must agree or refuse the order.
func TestRandomOperandOrder(t *testing.T) {
	if raced() {
		t.Skip("the programs run in a process without the race detector")
	}
	const programs = 400
	seed, err := orderSeed(os.Getenv("SCHEDTEST_ORDER_SEED"))
	if err != nil {
		t.Fatalf("SCHEDTEST_ORDER_SEED: %v", err)
	}
	r := orderProgram{rand.New(rand.NewPCG(seed, 1))}
	var src, setups, native strings.Builder
	fmt.Fprintf(&src, orderSource, programs)
	for i := range programs {
		var body []string
		for range 2 {
			body = append(body, "{ "+r.statement()+" }")
		}
		fmt.Fprintf(&src, "\nfunc r%d() observation {\n\to, x := fresh(), 1\n\t%s\n\treturn o.observe(x)\n}\n", i, strings.Join(body, "\n\t"))
		fmt.Fprintf(&setups, "\tfunc(s *schedtest.Scenario, want observation) {\n\t\ts.Go(\"\", func(a *schedtest.Actor) {\n\t\t\tif got := r%d(); got != want { a.Fatal(got, want) }\n\t\t})\n\t},\n", i)
		fmt.Fprintf(&native, "\tr%d,\n", i)
	}
	fmt.Fprintf(&src, "\nvar setups = []func(*schedtest.Scenario, observation){\n%s}\n\nvar native = []func() observation{\n%s}\n", &setups, &native)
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
	for path, data := range map[string]string{"go.mod": mod, "go.sum": string(sums), "probe_test.go": src.String()} {
		if err := os.WriteFile(filepath.Join(dir, path), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command("go", "test", "-mod=mod", "-vet=off", "-count=1", "-v", ".")
	cmd.Dir = dir
	cmd.Env = moduleEnv(cmd)
	data, err := cmd.CombinedOutput()
	if err != nil {
		for _, m := range regexp.MustCompile(`program (\d+):`).FindAllSubmatch(data, 5) {
			_, body, _ := strings.Cut(src.String(), fmt.Sprintf("func r%s(", m[1]))
			body, _, _ = strings.Cut(body, "\n}\n")
			t.Logf("func r%s(%s\n}", m[1], body)
		}
		t.Fatalf("%v\n%s", err, data)
	}
	found := regexp.MustCompile(`(\d+) of \d+ programs open`).FindSubmatch(data)
	if found == nil {
		t.Fatalf("no result:\n%s", data)
	}
	if open, _ := strconv.Atoi(string(found[1])); open > programs/3 {
		t.Errorf("%d of %d programs refused, want fewer", open, programs)
	}
	t.Logf("%s", found[0])
}

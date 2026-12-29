package modeltest

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"testing"
)

// goTextValues holds the values that replace each $ name in a pattern.
var goTextValues = map[string][]string{
	// Indexes, and a few of them for expressions with several.
	"I": {"num(-1)", "num(0)", "num(2)", "num(3)", "num(4)", "num(5)", "num(1<<40)", "num(-1<<63)", "opaque(uint64(1<<63))", "opaque(uint8(200))", "opaque(uint32(7))", "opaque(int8(-3))"},
	"K": {"num(-1)", "num(0)", "num(4)", "opaque(uint64(1<<63))"},
	// Numbers.
	"N": {"-1", "0", "2", "70", "300", "-1 << 63", "1<<63 - 1"},
	"M": {"-1", "0", "3"},
	"B": {"int8", "uint8", "int16", "uint16", "int32", "uint32", "int64", "uint64", "uint", "grade", "myInt"},
	// Values that hold elements: a length of 3 in a capacity of 4.
	"X": {"xs", "arr", "str", "parr", "xs[:2]", "empty", "none"},
	"S": {"xs", "parr", "empty", "none"},
	// Types and values for conversions, comparisons and hashing.
	"T": {"int", "string", "[]any", "map[string]any", "error", "fmt.Stringer", "*int", "struct{ A any }", "myInt", "[2]myInt", "func(any) error", "chan<- int", "chan<- <-chan int", "<-chan <-chan int", "chan (<-chan int)", "interface{ M() }", "box[any]", "*box[myInt]", "[]byte", "rune", "valuer"},
	"C": {"error", "fmt.Stringer", "interface{ M() }", "valuer", "myErr", "*myErr", "*ptrErr", "multi"}, // for an error
	"V": {"nil", "1", `"a"`, "[]any{1}", "myInt(2)", "map[string]any{}", "struct{ A any }{1}", "struct{ A any }{[]int{1}}", "error(nil)", "myErr{}", "&ptrErr{}", "multi{}", "&num0", "[1]any{[]int{}}", "func() {}", "box[any]{}", "&box[myInt]{}", "make(chan int)", `errors.New("x")`},
	"W": {"nil", "1", `"a"`, "myInt(2)", "[]any{1}", "struct{ A any }{[]int{1}}", "multi{}", "box[any]{[]int{}}"},
	// Errors, and formats with the operands they do and do not fit.
	"E": {"nil", "io.EOF", `errors.New("x")`, "myErr{}", "&ptrErr{\"p\"}", "multi{nil}", "wrap{io.EOF}", "wrap{nil}", "wrap{multi{}}", `fmt.Errorf("w: %w", io.EOF)`, `errors.Join(io.EOF, nil, myErr{})`, "errors.Join(nil)"},
	"F": {"%v", "%+v", "%d", "%5d|", "%-5d|", "%05d", "%+d", "%x", "%#x", "%X", "% x", "%q", "%c", "%U", "%b", "%o", "%s", "%.1s", "%5s|", "%t", "%w", "%d%%", "%", "%z", "%v %v", "none"},
	"A": {"5", "-5", "uint8(200)", "'x'", `"a\u00e9"`, `""`, "true", "nil", "grade(3)", `levelName("l")`, `errors.New("e")`, "io.EOF", "error(nil)", "myErr{}"},
}

// goTexts are the patterns of the programs that TestGoTexts compares. Each
// $ name stands for every value in goTextValues. A program passes its
// result to sink. The test fails for a pattern that the interpreter refuses
// with every value, so conversions of slices to arrays and of runes to
// strings, slices.Insert and a deferred panic builtin are missing.
var goTexts = []string{
	// Bounds.
	`sink($X[$I])`,
	`parr[$I]++`,
	`xs[$I] = 1`,
	`sink(len($X[$I:]))`,
	`sink(len($X[:$I]))`,
	`sink(len($X[$K:$K]))`,
	`sink(cap($S[$K:]))`,
	`sink(cap($S[$K:$K:$K]))`,
	`var p *[3]int; sink(p[$I])`,
	`var p *[3]int; sink(len(p[$K:]))`,
	`var i int; for i, (_) = range (*parr) {}; sink(i)`,
	`var x int; for (_), x = range xs {}; sink(x)`,
	`sink(string(uint64(num($N))))`,
	`sink(len(make([]int, $I%64)))`,
	`sink(cap(make([]int, int($K), int($K))))`,
	`sink(cap(make(chan int, $I%64)))`,
	`sink(len(slices.Delete([]int{1, 2, 3}, int($K), int($K))))`,
	`sink(cap(slices.Grow([]int(nil), num($M))) >= 0)`,
	`sink(strings.Repeat("ab", num($N)))`,
	`sink(strings.Repeat("", num($N)))`,

	// Arithmetic and conversions.
	`sink(fmt.Sprint(float32(num($N)) / float32(num($M))))`,
	`sink(fmt.Sprint(float64(uint64(num($N)))))`,
	`sink(fmt.Sprint(int32(float64(num($N)))))`,
	`z := complex(float32(num($M)), float32(2)); sink(fmt.Sprint(complex128(z*z - 1)))`,
	`x := float64(num($M)); sink(fmt.Sprintf("%.2f %v", x, complex(x, -x)))`,
	`sink(num($N) / num($M))`,
	`sink(num($N) % num($M))`,
	`sink(1 << num($N))`,
	`sink(-5 >> num($N))`,
	`sink(int($B(num($N))))`,
	`sink(quo($B(num($N)), num($M)))`,
	`sink(int($B(num(-5)) << num($N)))`,
	`sink(int($B(num(-5)) >> num($N)))`,
	`sink(string([]byte(str)))`,
	`sink(strconv.Itoa(num($N)))`,

	// Interfaces.
	`sink(any($V).($T))`,
	`_, ok := any($W).($T); sink(ok)`,
	`var e error; sink(e.($C))`,
	`var e error = myErr{}; sink(e.($C))`,
	`sink(any($V) == any($W))`,
	`sink(struct{ A, B any }{1, $W} == struct{ A, B any }{1, $W})`,
	`sink([2]any{$W, 1} == [2]any{$W, 1})`,

	// Maps.
	`var m map[string]int; m["a"] = 1`,
	`var m map[string]int; delete(m, "a"); sink(m["a"])`,
	`var m sync.Map; m.Store($V, 1)`,
	`var m sync.Map; _, ok := m.Load($V); sink(ok)`,
	`var m sync.Map; m.Delete($V)`,
	`var m sync.Map; _, ok := m.LoadOrStore($V, 1); sink(ok)`,

	// Nil receivers.
	`var p *myInt; sink(p.V())`,
	`var p *myInt; sink(p.P())`,
	`var p *myInt; sink(int(*p))`,
	`var p *myInt; f := p.V; sink(f())`,
	`var p *myInt; f := p.P; sink(f())`,
	`var p *myInt; sink((*myInt).V(p))`,
	`var p *myInt; sink(opaque[valuer](p).V())`,
	`var v valuer; sink(v.V())`,
	`var v valuer; f := v.V; sink(f())`,
	`sink(opaque[valuer](outerInt{}).V())`,
	`var o outerInt; sink(o.V())`,
	`var p *outerInt; sink(p.V())`,
	`var p *outerInt; sink(opaque[valuer](p).V())`,
	`var s fmt.Stringer; sink(s.String())`,
	`var e error; sink(e.Error())`,
	`var p *ptrErr; sink(p.Error())`,
	`var p *myErr; sink(opaque[error](p).Error())`,

	// Nil receivers of generic types.
	`var p *box[int]; sink(p.Get())`,
	`var p *box[int]; sink(p.Nil())`,
	`var p *box[int]; sink(*p.Ptr())`,
	`var p *box[int]; sink(p.V)`,
	`var p *box[int]; f := p.Get; sink(f())`,
	`var p *box[int]; sink((*box[int]).Get(p))`,
	`var p *box[int]; sink(opaque[getter](p).Get())`,
	`var p *box[int]; f := opaque[getter](p).Get; sink(f())`,
	`var p *box[myInt]; sink(p.Get().V())`,
	`var p box[*myInt]; sink(p.Get().V())`,
	`var g getter; sink(g.Get())`,
	`sink(opaque[getter](outer{}).Get())`,
	`var o outer; sink(o.Get())`,
	`var p *outer; sink(opaque[getter](p).Get())`,

	// Nil callbacks.
	`var f func(); f()`,
	`var f func(); defer f()`,
	`var f func(int) int; sink(f(1))`,
	`var f struct{ f func() }; f.f()`,
	`var o sync.Once; o.Do(nil)`,
	`var o sync.Once; func() { defer func() { recover() }(); o.Do(nil) }(); o.Do(func() { sink(1) })`,
	`sync.OnceFunc(nil)()`,
	`sink(sync.OnceValue[int](nil)())`,
	`slices.SortFunc(xs, nil)`,
	`slices.SortFunc(empty, nil)`,
	`sink(slices.IndexFunc(xs, nil))`,
	`sink(slices.ContainsFunc(none, nil))`,

	// Locks and counters whose misuse recover can stop.
	`var mu *sync.Mutex; mu.Lock()`,
	`var mu *sync.Mutex; mu.Unlock()`,
	`var mu *sync.RWMutex; mu.RLock()`,
	`var l sync.Locker; l.Lock()`,
	`var l sync.Locker; l.Unlock()`,
	`var c sync.Cond; c.Wait()`,
	`var c *sync.Cond; c.Signal()`,
	`var wg *sync.WaitGroup; wg.Done()`,
	`var wg sync.WaitGroup; wg.Done()`,
	`var wg sync.WaitGroup; wg.Add(num($M))`,
	`var wg sync.WaitGroup; wg.Add(2); wg.Add(-num($M))`,
	`var v atomic.Value; v.Store($W)`,
	`var v atomic.Value; v.Store(1); v.Store($W)`,
	`var v atomic.Value; v.Store(1); sink(v.Swap($W))`,
	`var v atomic.Value; v.Store(1); sink(v.CompareAndSwap(1, $W))`,
	`var v atomic.Value; v.Store($V); sink(v.CompareAndSwap($W, 1))`,
	`var n *atomic.Int64; n.Add(1)`,
	`var n *int64; atomic.AddInt64(n, 1)`,

	// Channels.
	`var c chan int; close(c)`,
	`c := make(chan int); close(c); close(c)`,
	`c := make(chan int, 1); close(c); c <- 1`,
	`c := make(chan int, 1); close(c); select { case c <- 1: default: }`,
	`c := make(chan int, 1); c <- 1; close(c); select { case c <- 1: default: sink(1) }`,
	`c := make(chan int); close(c); x, ok := <-c; sink(x == 0 && !ok)`,
	`c := make(chan int); close(c); defer close(c)`,
	`var c chan int; select { case c <- 1: case <-c: default: sink(len(c) + cap(c)) }`,
	`var c chan<- int; close(c)`,
	`sink(cap(make(chan struct{}, $K)))`,

	// Panics and errors.
	`panic($V)`,
	`panic(fmt.Sprintf("%d", 1))`,
	`panic(fmt.Errorf("%w", io.EOF))`,
	`defer func() { panic(recover()) }(); panic("first")`,
	`var e error = $E; sink(e)`,
	`sink(errors.Is($E, $E))`,
	`sink(errors.Unwrap($E))`,
	`sink(errors.Is(errors.Join($E, myErr{}), $E))`,
	`sink(errors.As($E, new(myErr)))`,
	`var p *ptrErr; sink(errors.As($E, &p))`,
	`var target any; sink(errors.As($E, target))`,
	`sink(errors.As($E, new(int)))`,
	`sink(errors.As($E, 1))`,
	`var p *error; sink(errors.As($E, p))`,

	// Formatting.
	`sink(fmt.Sprintf("$F", $A))`,
	`sink(fmt.Sprintf("$F"))`,
	`sink(fmt.Errorf("a %w b", $A))`,
	`sink(fmt.Errorf("$F: %w", $A, errors.New("e")))`,
	`sink(errors.Is(fmt.Errorf("a: %w", $E), $E))`,
	`sink(errors.Unwrap(fmt.Errorf("$F", io.EOF)))`,
	`sink(fmt.Sprint($A, $A))`,
	`sink(fmt.Sprintln($A, 1))`,
}

// goCrashes are the patterns of programs that end the process. The test
// leaves out concurrent map access, which Go detects only by chance, a
// deadlock, which schedtest reports in its own words, and running out of
// stack or memory.
var goCrashes = []string{
	`var mu sync.Mutex; mu.Unlock()`,
	`var mu sync.Mutex; mu.Lock(); mu.Unlock(); defer mu.Unlock()`,
	`var mu sync.Mutex; var l sync.Locker = &mu; l.Unlock()`,
	`var mu sync.Mutex; f := mu.Unlock; f()`,
	`var mu sync.RWMutex; mu.Unlock()`,
	`var mu sync.RWMutex; mu.RUnlock()`,
	`var mu sync.RWMutex; mu.RLock(); mu.Unlock()`,
	`var mu sync.RWMutex; mu.Lock(); mu.RUnlock()`,
	`var mu sync.RWMutex; mu.RLocker().Unlock()`,
	`var mu sync.Mutex; sync.NewCond(&mu).Wait()`,
	`var f func(); go f()`,
	`go func() { var p *myInt; p.P() }()`,
	`go func() { panic("other") }()`,
	`time.AfterFunc(0, func() { panic(io.EOF) })`,
}

var goTextName = regexp.MustCompile(`\$[A-Z]\b`)

// expandGoText returns pattern with every combination of values for its $
// names, in the order of goTextValues.
func expandGoText(pattern string) ([]string, error) {
	at := goTextName.FindStringIndex(pattern)
	if at == nil {
		return []string{pattern}, nil
	}
	var texts []string
	name := pattern[at[0]+1 : at[1]]
	values := goTextValues[name]
	if len(values) == 0 {
		return nil, fmt.Errorf("no values for $%s", name)
	}
	for _, value := range values {
		expanded, err := expandGoText(pattern[:at[0]] + value + pattern[at[1]:])
		if err != nil {
			return nil, err
		}
		texts = append(texts, expanded...)
	}
	return texts, nil
}

func TestGoTextNames(t *testing.T) {
	if texts, err := expandGoText("sink($N + $Z)"); err == nil {
		t.Errorf("unknown name silently produced %d programs", len(texts))
	}
	if texts, err := expandGoText("sink($N + $M)"); err != nil || len(texts) != len(goTextValues["N"])*len(goTextValues["M"]) {
		t.Errorf("expansion: %d programs, %v", len(texts), err)
	}
}

// TestGoTexts generates small programs that index, convert, compare, call,
// lock, send and format with ordinary and with wrong operands. It compares
// the value or panic of each one in Go with the interpreter. The programs
// have one actor, so they do not depend on a schedule.
func TestGoTexts(t *testing.T) {
	if strconv.IntSize < 64 {
		t.Skip("some operands need a 64-bit int")
	}
	t.Parallel()
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	sums, err := os.ReadFile("../../go.sum")
	if err != nil {
		t.Fatal(err)
	}
	compare, err := os.ReadFile("testdata/gotexts/compare_test.go")
	if err != nil {
		t.Fatal(err)
	}

	var src, tables bytes.Buffer
	src.WriteString(`package gotexts

import (
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/loov/schedtest"
)

var (
	_ = strconv.Itoa
	_ = time.Now
)
`)
	n := 0
	for _, list := range []struct {
		name     string
		patterns []string
	}{{"programs", goTexts}, {"crashes", goCrashes}} {
		fmt.Fprintf(&tables, "\nvar %s = []program{\n", list.name)
		for i, pattern := range list.patterns {
			texts, err := expandGoText(pattern)
			if err != nil {
				t.Fatalf("%s: %v", pattern, err)
			}
			for _, text := range texts {
				fmt.Fprintf(&src, `
func run%[1]d() string {
	return text(func(sink func(any)) {
		xs, arr, str, empty, none, num0 := []int{1, 2, 3, 4}[:3], [3]int{1, 2, 3}, "abc", []int{}, []int(nil), 0
		parr := &arr
		_, _, _, _, _, _, _ = xs, arr, str, empty, none, num0, parr
		%[2]s
	})
}
func setup%[1]d(s *schedtest.Scenario, want string) { check(s, want, run%[1]d) }
`, n, text)
				fmt.Fprintf(&tables, "\t{%d, %q, run%[3]d, setup%[3]d},\n", i, text, n)
				n++
			}
		}
		tables.WriteString("}\n")
	}

	dir := t.TempDir()
	mod := fmt.Sprintf("module gotexts\n\ngo 1.26.0\nrequire github.com/loov/schedtest v0.0.0\nreplace github.com/loov/schedtest => %q\n", root)
	for path, data := range map[string][]byte{
		"go.mod":           []byte(mod),
		"go.sum":           sums,
		"compare_test.go":  compare,
		"host_test.go":     []byte("//go:build !schedtest_ssa\n\npackage gotexts\nimport (\"testing\";st \"github.com/loov/schedtest\")\nfunc TestMain(*testing.M){st.CompiledTestMain(nil)}\n"),
		"programs_test.go": slices.Concat(src.Bytes(), tables.Bytes()),
	} {
		if err := os.WriteFile(filepath.Join(dir, path), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	args := []string{"test", "-mod=mod", "-vet=off", "-gcflags=-e", "-count=1"}
	if testing.Verbose() {
		args = append(args, "-v")
	}
	cmd := exec.Command("go", append(args, ".")...)
	cmd.Dir = dir
	cmd.Env = moduleEnv(cmd, "GOFLAGS=-vet=off")
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, output)
	}
	t.Logf("%s", output)
}

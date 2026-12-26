package compiler

import (
	"go/version"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/loov/schedtest/internal/gosource"
)

// TestBuildConstraint checks that the output carries the build constraint
// of the files it was generated from, and of no others.
func TestBuildConstraint(t *testing.T) {
	const scenario = "package box\n//schedtest:scenario Fill Box.put*2\n"
	other := "package box\n//schedtest:scenario Again Box.put\n"
	host := "box_" + runtime.GOOS + "_test.go"
	const line = "//go:build !a\n\npackage box\n"
	const cup = "package box\nimport \"sync\"\ntype Cup struct{ mu sync.Mutex; "
	const atomic = "package box\nimport \"github.com/loov/schedtest\"\ntype Cup struct{ N int }\n//schedtest:actor\nfunc Dip(a *schedtest.Actor, c *Cup) { a.Step(\"sip\"); c.Put() }\n//schedtest:atomic\nfunc(c *Cup) Put(){ "
	const cupTest = "package box\n//schedtest:scenario Sip Cup.Put*2\n"
	// limited returns a method that compares with a constant expression.
	limited := func(imports, limit, more string) string {
		return "package box\nimport (\"sync\"; " + imports + ")\ntype Cup struct{ mu sync.Mutex; N int }\n" + more +
			"\nfunc (c *Cup) Put() { c.mu.Lock(); if c.N < " + limit + " { c.N++ }; c.mu.Unlock() }\n"
	}
	wide := "//go:build !386 && !arm && !mips && !mipsle"
	if strconv.IntSize == 32 {
		wide = "//go:build 386 || arm || mips || mipsle"
	}
	for _, tt := range []struct {
		name       string
		files      map[string]string
		opts       Options
		want, fail string
	}{
		{name: "none", files: map[string]string{"box_test.go": scenario}},
		{name: "line", files: map[string]string{"box_test.go": "//go:build !integration\n\n" + scenario}, want: "//go:build !integration"},
		{name: "file name", files: map[string]string{host: scenario}, want: "//go:build " + runtime.GOOS},
		{name: "both", files: map[string]string{host: "//go:build !a || !b\n\n" + scenario}, want: "//go:build " + runtime.GOOS + " && (!a || !b)"},
		{name: "shared", files: map[string]string{"box_test.go": "//go:build !a\n\n" + scenario, "again_test.go": "//go:build !a\n\n" + other}, want: "//go:build !a"},
		{name: "mixed", files: map[string]string{"box_test.go": "//go:build !a\n\n" + scenario, "again_test.go": other}, fail: `again_test.go is built for "every build" and box_test.go for "!a"`},
		{name: "unrelated", files: map[string]string{"box_test.go": scenario, "more_test.go": "//go:build !a\n\npackage box\n"}},
		{name: "state", opts: Options{State: "num"}, files: map[string]string{"num.go": "//go:build !a\n\npackage box\ntype num struct{ N int }\n", "box_test.go": scenario}, want: "//go:build !a"},

		// The constraint also covers the files with the selected code.
		{name: "named type", files: map[string]string{"box_test.go": cupTest, "cup_" + runtime.GOOS + ".go": cup + "Last item }\ntype item int\nfunc (c *Cup) Put() { c.mu.Lock(); c.Last++; c.mu.Unlock() }\n"}, want: "//go:build " + runtime.GOOS},
		{name: "method", files: map[string]string{"box_test.go": cupTest, "cup.go": cup + "N int }\n", "put.go": line + "func (c *Cup) Put() { c.mu.Lock(); c.N++; c.mu.Unlock() }\n"}, want: "//go:build !a"},
		{name: "helper", files: map[string]string{"box_test.go": cupTest, "cup.go": cup + "N int }\nfunc (c *Cup) Put() { c.mu.Lock(); c.put(); c.mu.Unlock() }\n", "put.go": line + "func (c *Cup) put() { c.N++ }\n"}, want: "//go:build !a"},
		{name: "atomic helper", files: map[string]string{"cup.go": atomic + "bump(c) }\n", "helper.go": line + "func bump(c *Cup) { c.N++ }\n"}, want: "//go:build !a"},
		{name: "atomic transitive call", files: map[string]string{"cup.go": atomic + "c.help() }\nfunc(c *Cup) help(){ func(){ bump(&c.N) }() }\n", "helper.go": line + "func bump[T ~int](n *T) { *n++ }\n"}, want: "//go:build !a"},
		{name: "atomic interface call", files: map[string]string{"cup.go": atomic + "var x interface{ help() } = c; x.help() }\n", "helper.go": line + "func(c *Cup) help(){ c.N++ }\n"}, want: "//go:build !a"},
		{name: "field type", files: map[string]string{"box_test.go": cupTest, "cup.go": cup + "P pair }\nfunc (c *Cup) Put() { c.mu.Lock(); c.P.N++; c.mu.Unlock() }\n", "pair.go": line + "type pair struct{ N, M int }\n"}, want: "//go:build !a"},
		{name: "constant", files: map[string]string{"box_test.go": cupTest, "cup.go": cup + "N int }\nconst full = size + 1\nfunc (c *Cup) Put() { c.mu.Lock(); if c.N < full { c.N++ }; c.mu.Unlock() }\n", "size.go": line + "const size = 1\n"}, want: "//go:build !a"},
		{name: "array length", files: map[string]string{"box_test.go": cupTest, "cup.go": cup + "N [size]int }\nfunc (c *Cup) Put() { c.mu.Lock(); c.N[0]++; c.mu.Unlock() }\n", "size.go": line + "const size = 1\n"}, want: "//go:build !a"},
		{name: "once", files: map[string]string{"box_test.go": "package box\n//schedtest:scenario Sip Cup.Put*2\n", "cup.go": cup + "N int; open func() }\nfunc (c *Cup) Put() { c.mu.Lock(); c.open(); c.mu.Unlock() }\n", "open.go": line + "import \"sync\"\nfunc newCup() *Cup { c := &Cup{}; c.open = sync.OnceFunc(func() { c.N++ }); return c }\n"}, want: "//go:build !a"},
		{name: "condition", files: map[string]string{"box_test.go": cupTest, "cup.go": cup + "N int; c sync.Cond }\nfunc (c *Cup) Put() { c.mu.Lock(); c.N++; c.c.Signal(); c.mu.Unlock() }\n", "bind.go": line + "func (c *Cup) bind() { c.c.L = &c.mu }\n"}, want: "//go:build !a"},
		{name: "scenario function", files: map[string]string{"box_test.go": "package box\nimport \"github.com/loov/schedtest\"\n//schedtest:scenario\nfunc Sip(s *schedtest.Scenario) { var n item; s.Go(\"a\", func(a *schedtest.Actor) { n++ }) }\n", "item.go": line + "type item int\n"}, want: "//go:build !a"},
		{name: "several", files: map[string]string{"box_test.go": "//go:build !a && !b\n\n" + cupTest, "cup.go": "//go:build !b\n\n" + cup + "N item }\n", "put.go": "//go:build !a && !c\n\npackage box\nfunc (c *Cup) Put() { c.mu.Lock(); c.N++; c.mu.Unlock() }\n", "item.go": "package box\ntype item int\n"}, want: "//go:build !a && !b && !c"},
		{name: "native", opts: Options{Native: "Cup"}, files: map[string]string{"cup.go": cup + "N int }\n", "put.go": line + "func (c *Cup) Put(n int) { c.mu.Lock(); c.N += n; c.mu.Unlock() }\n"}, want: "//go:build !a"},
		{name: "state field", opts: Options{State: "num"}, files: map[string]string{"num.go": "package box\ntype num struct{ P pair }\n", "pair.go": line + "type pair struct{ N int }\n"}, want: "//go:build !a"},
		{name: "state definition", opts: Options{State: "num"}, files: map[string]string{"num.go": "package box\ntype num alias\ntype alias = pair[int]\n", "pair.go": line + "type pair[T any] struct{ N T }\n"}, want: "//go:build !a"},
		{name: "state definition through alias", opts: Options{State: "num"}, files: map[string]string{"num.go": "package box\ntype num alias\ntype pair struct{ N int }\n", "alias.go": line + "type alias = pair\n"}, want: "//go:build !a"},
		{name: "state field from another package", opts: Options{State: "num"}, files: map[string]string{"num.go": "package box\nimport \"example.test/overlay/sub\"\ntype num struct{ P sub.Pair }\n", "sub/pair.go": "//go:build !a\n\npackage sub\ntype Pair struct{ N int }\n"}, want: "//go:build !a"},
		{name: "omitted imported field", opts: Options{State: "num", Omit: "P"}, files: map[string]string{"num.go": "package box\nimport \"example.test/overlay/sub\"\ntype num struct{ N int; P sub.Pair }\n", "sub/pair.go": "//go:build !a\n\npackage sub\ntype Pair struct{ N int }\n"}},
		{name: "omitted field", opts: Options{State: "num", Omit: "P"}, files: map[string]string{"num.go": "package box\ntype num struct{ N int; P pair }\n", "pair.go": line + "type pair struct{ N int }\n"}},
		{name: "unrelated code", files: map[string]string{"box_test.go": cupTest, "cup.go": cup + "N int }\nfunc (c *Cup) Put() { c.mu.Lock(); c.N++; c.mu.Unlock() }\nfunc (c *Cup) log() { print(size) }\n", "size.go": line + "const size = 1\n"}},
		{name: "old go version", files: map[string]string{"box_test.go": cupTest, "cup.go": "//go:build go1.20\n\n" + cup + "N [2]int }\nfunc (c *Cup) Put() { c.mu.Lock(); c.N[0]++; c.mu.Unlock() }\n"}},
		{name: "plus build", files: map[string]string{"box_test.go": "// +build !a,!b !c\n// +build !d\n\n" + scenario}, want: "//go:build ((!a && !b) || !c) && !d"},
		{name: "plus build in the package doc", files: map[string]string{"box_test.go": "// +build a\n" + scenario}},
		{name: "plus build and line", files: map[string]string{"box_test.go": "//go:build !a\n// +build !b\n\n" + scenario}, want: "//go:build !a"},
		{name: "old go version with directives", files: map[string]string{"box_test.go": "//go:build go1.21\n\n" + scenario, "again_test.go": other}},
		{name: "old go version in a term", files: map[string]string{"box_test.go": "//go:build (go1.21 && !a) || (go1.20 && !b) || !go1.18\n\n" + scenario}, want: "//go:build !a || !b"},
		{name: "new go version", files: map[string]string{"box_test.go": "//go:build go1.21 && !go1.99\n\n" + scenario}, want: "//go:build !go1.99"},
		{name: "patch tag", files: map[string]string{"box_test.go": "//go:build !go1.25.1\n\n" + scenario}, want: "//go:build !go1.25.1"},
		{name: "candidate tag", files: map[string]string{"box_test.go": "//go:build !go1.25rc1\n\n" + scenario}, want: "//go:build !go1.25rc1"},
		{name: "always", files: map[string]string{"box_test.go": "//go:build !a || go1.21\n\n" + scenario, "again_test.go": other}},
		{name: "order", files: map[string]string{"box_test.go": "//go:build !(!c && b) && !a && !a && " + runtime.GOOS + "\n\n" + scenario, "more_" + host: "//go:build !a && (!b || c)\n\n" + other}, want: "//go:build (!b || c) && !a && " + runtime.GOOS},

		// Values that depend on the size of int, and constants of other
		// packages.
		{name: "int size", files: map[string]string{"box_test.go": cupTest, "cup.go": limited(`"strconv"`, "strconv.IntSize", "")}, want: wide},
		{name: "largest int", files: map[string]string{"box_test.go": cupTest, "cup.go": limited(`"math"`, "math.MaxInt", "")}, want: wide},
		{name: "own int size", files: map[string]string{"box_test.go": cupTest, "cup.go": limited(``, "bits/8", "const bits = 32 << (^uint(0) >> 63)")}, want: wide},
		{name: "sizeof", files: map[string]string{"box_test.go": cupTest, "cup.go": limited(`"unsafe"`, "int(unsafe.Sizeof(uintptr(0)))", "")}, want: wide},
		{name: "int size as a length", files: map[string]string{"box_test.go": cupTest, "cup.go": cup + "N [size]int }\nfunc (c *Cup) Put() { c.mu.Lock(); c.N[0]++; c.mu.Unlock() }\n", "size.go": "package box\nimport \"math/bits\"\nconst size = bits.UintSize\n"}, want: wide},
		{name: "int size of a package", files: map[string]string{"box_test.go": cupTest, "cup.go": limited(`"example.test/overlay/size"`, "size.Words", ""), "size/size.go": "package size\nimport \"math/bits\"\nconst Words = 4 * bits.UintSize\n"}, want: wide},
		{name: "array of a package", files: map[string]string{"box_test.go": cupTest, "cup.go": strings.Replace(limited(`"example.test/overlay/size"`, "len(c.S.Words)", ""), "N int", "N int; S size.Set", 1), "size/size.go": "package size\nimport \"strconv\"\ntype Set struct{ Words [128/strconv.IntSize]int }\n"}, want: wide},
		{name: "scenario int size", files: map[string]string{"box_test.go": "package box\nimport (\"math/bits\"; \"github.com/loov/schedtest\")\n//schedtest:scenario\nfunc Sip(s *schedtest.Scenario) { var n int; s.Group(\"a\", bits.UintSize/32, func(a *schedtest.Actor) { n++ }) }\n"}, want: wide},
		{name: "system of a package", files: map[string]string{"box_test.go": cupTest, "cup.go": limited(`"example.test/overlay/size"`, "size.Pages", ""), "size/size.go": "package size\nconst Pages = 2 * page\n", "size/page_" + runtime.GOOS + ".go": "package size\nconst page = 4\n"}, want: "//go:build " + runtime.GOOS},
		{name: "same size everywhere", files: map[string]string{"box_test.go": cupTest, "cup.go": limited(`"math"; "time"; "unicode/utf8"; "strconv"; "unsafe"; "example.test/overlay/size"`, "limit", "const limit = int(time.Second/time.Millisecond)*utf8.UTFMax + math.MaxInt8 + size.Pages + int(unsafe.Sizeof(int32(0)))\nconst big = strconv.IntSize > 16\nfunc init() { if big { print(strconv.IntSize) } }"), "size/size.go": "package size\nconst Pages = int(4)\n", "size/page_" + runtime.GOOS + ".go": "package size\nconst page = 4\n"}},
		{name: "same result everywhere", files: map[string]string{"box_test.go": cupTest, "cup.go": strings.Replace(limited(`"strconv"`, "9", ""), "c.N < 9", "strconv.IntSize > 16", 1)}},
		{name: "size through constant", files: map[string]string{"box_test.go": cupTest, "cup.go": limited(`"unsafe"; "example.test/overlay/size"`, "limit", "const limit = int(unsafe.Sizeof(size.Word(0)))"), "size/word_" + runtime.GOOS + ".go": "package size\ntype Word int32\n"}, want: "//go:build " + runtime.GOOS},
		{name: "size through alias", files: map[string]string{"box_test.go": cupTest, "cup.go": limited(`"unsafe"; "example.test/overlay/size"`, "int(unsafe.Sizeof(Word(0)))", "type Word = size.Word"), "size/word_" + runtime.GOOS + ".go": "package size\ntype Word int32\n"}, want: "//go:build " + runtime.GOOS},
		{name: "size of result", files: map[string]string{"box_test.go": cupTest, "cup.go": limited(`"unsafe"; "example.test/overlay/size"`, "int(unsafe.Sizeof(size.Value()))", ""), "size/value.go": "//go:build !a\n\npackage size\nfunc Value() int32 { return 0 }\n"}, want: "//go:build !a"},
		{name: "size of method result", files: map[string]string{"box_test.go": cupTest, "cup.go": limited(`"unsafe"; "example.test/overlay/size"`, "int(unsafe.Alignof(size.Num(0).Value()))", ""), "size/num.go": "package size\ntype Num int\nfunc Value() int { return 0 }", "size/value.go": "//go:build !a\n\npackage size\nfunc (Num) Value() int32 { return 0 }\n"}, want: "//go:build !a"},
		{name: "size through signature", files: map[string]string{"box_test.go": cupTest, "cup.go": limited(`"unsafe"; "example.test/overlay/size"`, "int(unsafe.Sizeof(*size.Value[int]()))", ""), "size/num.go": "package size\nimport \"example.test/overlay/word\"\nfunc Value[T any]() *word.Word { return nil }", "word/word.go": "//go:build !a\n\npackage word\ntype Word = int32\n"}, want: "//go:build !a"},
		{name: "local result", files: map[string]string{"box_test.go": cupTest, "cup.go": limited(`"unsafe"`, "int(unsafe.Sizeof(value()))", "func value() [size]int16 { return [size]int16{} }"), "size.go": line + "const size = 1\n"}, want: "//go:build !a"},
		{name: "unrelated function body", files: map[string]string{"box_test.go": cupTest, "cup.go": limited(`"unsafe"`, "int(unsafe.Sizeof(value()))", "func value() int16 { return size }"), "size.go": line + "const size = 1\n"}},
		{name: "size of variable", files: map[string]string{"box_test.go": cupTest, "cup.go": limited(`"unsafe"; "example.test/overlay/size"`, "int(unsafe.Sizeof(size.Value))", ""), "size/value_" + runtime.GOOS + ".go": "package size\nvar Value int16\n"}, want: "//go:build " + runtime.GOOS},
		{name: "alignment through pointer", files: map[string]string{"box_test.go": cupTest, "cup.go": limited(`"unsafe"; "example.test/overlay/size"`, "int(unsafe.Alignof(*size.Value))", ""), "size/size.go": "package size\nimport \"example.test/overlay/word\"\nvar Value = &word.Value\n", "word/word_" + runtime.GOOS + ".go": "package word\nvar Value int16\n"}, want: "//go:build " + runtime.GOOS},
		{name: "array variable", files: map[string]string{"box_test.go": cupTest, "cup.go": limited("", "len(table)", "var table [size]int"), "size.go": line + "const size = 4\n"}, want: "//go:build !a"},
		{name: "array variable abroad", files: map[string]string{"box_test.go": cupTest, "cup.go": limited("\"example.test/overlay/size\"", "len(size.Table)", ""), "size/size_" + runtime.GOOS + ".go": "package size\nvar Table [4]int\n"}, want: "//go:build " + runtime.GOOS},
		{name: "array variable alias", files: map[string]string{"box_test.go": cupTest, "cup.go": limited("\"example.test/overlay/size\"", "cap(size.Table)", ""), "size/size.go": "package size\nimport \"example.test/overlay/word\"\nvar Table = &word.Table\n", "word/word_" + runtime.GOOS + ".go": "package word\nvar Table [4]int\n"}, want: "//go:build " + runtime.GOOS},
		{name: "size through type", files: map[string]string{"box_test.go": cupTest, "cup.go": limited(`"example.test/overlay/size"`, "len(size.Words{})", ""), "size/size.go": "package size\nimport \"example.test/overlay/word\"\ntype Words word.Words\n", "word/word_" + runtime.GOOS + ".go": "package word\ntype Words [4]int\n"}, want: "//go:build " + runtime.GOOS},
		{name: "size through dot import", files: map[string]string{"box_test.go": cupTest, "cup.go": limited(`"example.test/overlay/size"`, "size.Words", ""), "size/size.go": "package size\nimport . \"strconv\"\nconst Words = IntSize\n"}, want: wide},
		{name: "line comment", files: map[string]string{host: "//line box.y:1\n" + scenario}, want: "//go:build " + runtime.GOOS},
	} {
		t.Run(tt.name, func(t *testing.T) {
			tt.files["box.go"] = overlayBox
			overlayModule(t, tt.files)
			tt.opts.Tests = true
			err := tt.opts.Generate(".", DefaultOutput)
			if tt.fail != "" {
				if err == nil || !strings.Contains(err.Error(), tt.fail) {
					t.Fatalf("got %v, want %q", err, tt.fail)
				}
				if _, err := testOverlay(t); err != nil {
					t.Fatal("the overlay serves one build and needs no constraint:", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			code, err := os.ReadFile(DefaultOutput)
			if err != nil {
				t.Fatal(err)
			}
			got := ""
			for line := range strings.Lines(string(code)) {
				if strings.HasPrefix(line, "//go:build") {
					got = strings.TrimSpace(line)
				}
			}
			if got != tt.want {
				t.Fatalf("got %q, want %q", got, tt.want)
			}
		})
	}
}

// A stale encoder would still compile under the other tag and merge
// states differing only in the added field.
func TestTaggedStateLayout(t *testing.T) {
	overlayModule(t, map[string]string{
		"state.go":   "package box\nimport \"example.test/overlay/sub\"\ntype State Data\ntype Data struct{ D sub.Data }\n",
		"sub/old.go": "//go:build !extra\n\npackage sub\ntype Data struct{ N int }\n",
		"sub/new.go": "//go:build extra\n\npackage sub\ntype Data struct{ N, M int }\n",
	})
	if err := (Options{State: "State", Tests: true}).Generate(".", DefaultOutput); err != nil {
		t.Fatal(err)
	}
	checkExcludedWithExtra(t)
}

// TestBuildFlags checks that Generate and Explain read the files that the
// flags of the build select.
func TestBuildFlags(t *testing.T) {
	overlayModule(t, map[string]string{
		"box.go":      overlayBox,
		"box_test.go": "//go:build extra\n\npackage box\n//schedtest:scenario Fill Box.put*2\n",
	})
	opts := Options{Tests: true, Build: gosource.Build{Flags: []string{"-tags=extra"}}}
	if report, err := opts.Explain(".", ""); err != nil {
		t.Error("explain:", report, err)
	}
	if err := opts.Generate(".", DefaultOutput); err != nil {
		t.Error("generate:", err)
	}
}

// TestGoEnvArch checks that an installed command folds constants with the
// int size of the GOARCH that go env -w sets, which go/build ignores.
func TestGoEnvArch(t *testing.T) {
	arch, want := "386", "//go:build 386 || arm || mips || mipsle"
	if strconv.IntSize == 32 {
		arch, want = "amd64", "//go:build !386 && !arm && !mips && !mipsle"
	}
	overlayModule(t, map[string]string{
		"box.go":      overlayBox,
		"box_test.go": "package box\n//schedtest:scenario Sip Cup.Put*2\n",
		"cup.go":      "package box\nimport (\"sync\"; \"strconv\")\ntype Cup struct{ mu sync.Mutex; N int }\nfunc (c *Cup) Put() { c.mu.Lock(); if c.N < strconv.IntSize { c.N++ }; c.mu.Unlock() }\n",
		"go.env":      "GOOS=linux\nGOARCH=" + arch + "\n",
	})
	env, err := filepath.Abs("go.env")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("GOENV", env)
	t.Setenv("GOOS", "")
	t.Setenv("GOARCH", "")
	gosource.Installed = true
	defer func() { gosource.Installed = false }()
	if err := (Options{Tests: true}).Generate(".", DefaultOutput); err != nil {
		t.Fatal(err)
	}
	code, err := os.ReadFile(DefaultOutput)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(code), want+"\n") {
		t.Fatalf("output lacks %q:\n%s", want, code)
	}
}

// TestCgoConstraint checks that a constant from a file that imports "C"
// limits the output to builds with cgo, as go/build does for the file.
func TestCgoConstraint(t *testing.T) {
	if out, err := exec.Command("go", "env", "CGO_ENABLED").Output(); err != nil || strings.TrimSpace(string(out)) != "1" {
		t.Skip("cgo is disabled", err)
	}
	overlayModule(t, map[string]string{
		"box.go":           overlayBox,
		"box_test.go":      "package box\n//schedtest:scenario Sip Cup.Put*2\n",
		"cup.go":           "package box\nimport (\"sync\"; \"example.test/overlay/size\")\ntype Cup struct{ mu sync.Mutex; N int }\nfunc (c *Cup) Put() { c.mu.Lock(); if c.N < size.Pages { c.N++ }; c.mu.Unlock() }\n",
		"size/size.go":     "package size\nconst Pages = 2 * page\n",
		"size/page.go":     "package size\nimport \"C\"\nconst page = 4\n",
		"size/page_off.go": "//go:build !cgo\n\npackage size\nconst page = 8\n",
	})
	if err := (Options{Tests: true}).Generate(".", DefaultOutput); err != nil {
		t.Fatal(err)
	}
	code, err := os.ReadFile(DefaultOutput)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(code), "//go:build cgo\n") {
		t.Fatalf("output lacks the cgo constraint:\n%s", code)
	}
}

// TestOldestGo checks that oldestGo is the language version of go.mod.
func TestOldestGo(t *testing.T) {
	data, err := os.ReadFile("../../go.mod")
	if err != nil {
		t.Fatal(err)
	}
	for line := range strings.Lines(string(data)) {
		if v, ok := strings.CutPrefix(strings.TrimSpace(line), "go "); ok {
			if got := version.Lang("go" + v); got != oldestGo {
				t.Fatalf("go.mod has %s, oldestGo is %s", got, oldestGo)
			}
			return
		}
	}
	t.Fatal("go.mod has no go line")
}

// TestNameTags compares file names with the rules of go/build.
func TestNameTags(t *testing.T) {
	for name, want := range map[string][]string{
		"queue.go":                   nil,
		"linux.go":                   nil,
		"linux_test.go":              nil,
		"queue_test.go":              nil,
		"queue_unix.go":              nil,
		"queue_linux.go":             {"linux"},
		"queue_arm64_test.go":        {"arm64"},
		"queue_linux_arm64_test.go":  {"linux", "arm64"},
		"queue_arm64_linux.go":       {"linux"},
		"queue_linux_darwin_test.go": {"darwin"},
		"queue_arm_arm64.go":         {"arm64"},
		"queue_linux_linux.go":       {"linux"},
		"queue_linux_test_test.go":   nil,
		"queue_linux_debug.go":       nil,
		"linux_amd64.go":             {"amd64"},
		"queue_sched_test.go":        nil,
	} {
		if got := nameTags(name); !slices.Equal(got, want) {
			t.Errorf("%s: got %q, want %q", name, got, want)
		}
	}
}

// A conversion through a local alias can still depend on build tags.
// With extra, converting 256 must preserve it instead of truncating to 0.
func TestTaggedConversion(t *testing.T) {
	overlayModule(t, map[string]string{
		"world.go": `package box
import "sync"
type W struct{mu sync.Mutex; N int}
type Middle = D
func(w *W) Put(){w.mu.Lock();w.N=256;w.N=int(Middle(w.N));w.mu.Unlock()}
//schedtest:scenario Run W.Put
`,
		"small.go": "//go:build !extra\n\npackage box\ntype D = int8\n",
		"large.go": "//go:build extra\n\npackage box\ntype D = int16\n",
	})
	if err := (Options{Tests: true}).Generate(".", DefaultOutput); err != nil {
		t.Fatal(err)
	}
	checkExcludedWithExtra(t)
}

func checkExcludedWithExtra(t *testing.T) {
	t.Helper()
	out, err := exec.Command("go", "list", "-tags=extra", "-f", "{{.IgnoredGoFiles}}", ".").CombinedOutput()
	if err != nil || !strings.Contains(string(out), DefaultOutput) {
		t.Fatalf("ignored files under extra: %s (%v)", out, err)
	}
}

func TestExcludedSingleFile(t *testing.T) {
	for _, expr := range []string{"!go1.22", "linux && !go1.22", "!(go1.20 || custom)"} {
		t.Run(expr, func(t *testing.T) {
			overlayModule(t, map[string]string{
				"old.go": "//go:build " + expr + "\n\npackage box\n//schedtest:state\ntype State struct{ N int }\n",
			})
			if err := (Options{}).Generate("old.go", DefaultOutput); err == nil || !strings.Contains(err.Error(), "old.go") || !strings.Contains(err.Error(), "build constraint") {
				t.Fatalf("want excluded input error, got %v", err)
			}
		})
	}
}

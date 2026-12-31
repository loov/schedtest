package modeltest

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/loov/schedtest/internal/gosource"
	"golang.org/x/tools/go/ast/astutil"
)

const (
	wireDecode  = "encoding/json/internal/jsonwire/decode"
	jsonScanner = "encoding/json/scanner"
)

var wireErrorTests = []string{"ConsumeLiteral", "ConsumeString", "ConsumeNumber"}

// These tests first appeared after the oldest supported Go.
var newerTests = map[string]string{
	jsonScanner:              "IndentPrefix",
	"encoding/base32/base32": "DecodeCorruptOffset",
	"unicode/utf16/utf16":    "EncodeCapacity",
	"maps/maps-extra":        "CopyNilDst",
}

// Avoid tests of wall-clock progress, allocation counts and iteration order.
var stdlibTests = []struct{ file, required, extra string }{
	{"runtime/chan", "ChanSendInterface", ""},
	{"runtime/defer",
		`UnconditionalPanic AbortedPanic RecoverMatching ConditionalDefers
		OpenAndNonOpenDefers NonOpenAndOpenDefers`,
		`DisappearingDefer NonSSAableArgs DeferWithRepeatedRepanics
		Issue37688 Issue43921 Issue43920 Issue43941`},
	{"runtime/map",
		`MapOperatorAssignment MapAppendAssignment Alias IterGrowAndDelete
		MapHugeZero EmptyKeyAndValue NegativeZero MapAssignmentNan MapOperatorAssignmentNan`,
		`IncrementAfterDeleteValueInt IncrementAfterDeleteValueInt32
		IncrementAfterDeleteValueInt64 IncrementAfterDeleteKeyStringValueInt
		IncrementAfterDeleteKeyValueString IncrementAfterBulkClearKeyStringValueInt
		MapInterfaceKey EmptyMapWithInterfaceKey`},
	{"runtime/slice", "SideEffectOrder AppendOverlap AppendGeneric AppendOfArg", "MoveToHeapClosure1 MoveToHeapClosure2 MoveToHeapClosure3"},
	{"runtime/string", "IntString String2Slice", ""},
	{"sync/oncefunc", "OnceFuncPanic OnceValuePanic OnceValuesPanic OnceFuncPanicNil", ""},
	{"sync/once", "OncePanic", ""},
	{"sync/waitgroup", "WaitGroupMisuse WaitGroupGo", ""},
	{"sync/map", "CompareAndSwap_NonExistingKey", "MapRangeNestedCall"},
	{"sync/atomic/value", "Value ValueLarge ValuePanic", ""},
	{"context/x", "WithCancelCanceledParent", "WithoutCancel WithValueChecksKey"},
	{"time/tick", "Tick NewTickerLtZeroDuration TickerResetLtZeroDuration", ""},
	{"errors/errors", "NewEqual ErrorMethod", ""},
	{"errors/join", "JoinReturnsNil JoinErrorMethod", ""},
	{"io/io",
		`Copy CopyNegative CopyBuffer CopyBufferNil CopyReadFrom CopyWriteTo CopyPriority
		CopyReadErrWriteErr CopyN CopyNReadFrom CopyNWriteTo CopyNEOF ReadAtLeast
		ReadAtLeastWithDataAndEOF ReadAtLeastWithDataAndError SectionReader_ReadAt
		SectionReader_Seek SectionReader_Size SectionReader_Max NopCloserWriterToForwarding`, ""},
	{"bytes/buffer",
		`NewBuffer NewBufferString BasicOperations CapWithPreallocatedSlice CapWithSliceAndWrittenData
		Nil ReadFromPanicReader ReadFromNegativeReader WriteInvalidRune Next Peek ReadEmptyAtEOF
		ReadBytes ReadString UnreadByte`, ""},
	{"bytes/reader",
		`Reader ReadAfterBigSeek ReaderAt ReaderWriteTo ReaderLen UnreadRuneError ReaderDoubleUnreadRune
		ReaderReset ReaderCopyNothing ReaderLenSize ReaderZero`, ""},
	{"encoding/binary/varint", "Constants Varint Uvarint BufferTooSmall BufferTooBigWithOverflow Overflow NonCanonicalZero", ""},
	{"encoding/hex/hex",
		`Encode Decode EncodeToString DecodeString DecodeErr DecodeStringErr
		Dumper Dumper_doubleclose Dumper_earlyclose Dump EncoderDecoder DecoderErr`, ""},
	{"encoding/base32/base32",
		`Encode Decode DecodeCorrupt WithCustomPadding WithoutPadding DecodeWithPadding
		DecodeWithWrongPadding EncodedLen DecodedLen`, ""},
	{"encoding/base64/base64", "Encode Decode DecodeCorrupt EncodedLen DecodedLen NewLineCharacters", "DecodeBounds"},
	{"encoding/json/internal/jsonwire/wire", "QuoteRune CompareUTF16 TruncatePointer", ""},
	{jsonScanner, "Valid CompactAndIndent CompactSeparators IndentErrors", ""},
	{"encoding/json/encode", "HTMLEscape", ""},
	{"encoding/json/tags", "TagParsing", ""},
	{wireDecode, "ConsumeWhitespace ParseHexUint16 ParseUint", ""},
	{"cmp/cmp", "Or Sort", "Less Compare"},
	{"sort/search", "Search SearchEfficiency SearchWrappers SearchExhaustive FindExhaustive Find", ""},
	{"sort/sort",
		`SortIntSlice SortFloat64Slice SortFloat64sCompareSlicesSort SortStringSlice
		Ints Float64s Strings ReverseSortIntSlice BreakPatterns ReverseRange StableInts Adversary`,
		`Slice SortLarge_Random NonDeterministicComparison SortBM HeapsortBM StableBM Stability`},
	{"sort/sort_slices_benchmark", "", "StructSorts"},
	{"container/heap/heap", "Init0 Init1 Test Remove0 Remove1 Remove2", "Fix"},
	{"container/list/list",
		`List Extending Remove Issue4103 Issue6349 Move ZeroList
		InsertBeforeUnknownMark InsertAfterUnknownMark MoveUnknownMark`, ""},
	{"container/ring/ring", "CornerCases New Link1 Link2 Link3 Unlink LinkUnlink MoveEmptyRing", ""},
	{"maps/maps", "Clone CloneNil Equal EqualFunc DeleteFunc CloneWithDelete CloneWithMapAssign", "Copy"},
	{"slices/slices",
		`Equal Compare Index Contains Delete DeleteFunc DeletePanics DeleteClearTail DeleteFuncClearTail
		Clone Compact CompactClearTail CompactFuncClearTail Clip Reverse`,
		`InsertOverlap ReplaceOverlap EqualFunc CompareFunc IndexFunc ContainsFunc InsertPanics
		CompactFunc Replace ReplacePanics ReplaceGrow ReplaceClearTail ReplaceEndClearTail Repeat Nilness`},
	{"strings/builder", "Builder BuilderString BuilderReset", ""},
	{"unicode/utf16/utf16", "Constants RuneLen Encode AppendRune EncodeRune Decode DecodeRune IsSurrogate", ""},
	{"unicode/utf8/utf8",
		`RuneCount Constants FullRune EncodeRune AppendRune DecodeRune DecodeSurrogateRune
		Sequencing DecodeInvalidSequence NegativeRune`, "RuneLen ValidRune Valid"},
	{"path/path", "Clean Split Join Ext Base Dir IsAbs", ""},
	{"path/match", "Match", ""},
	{"net/netip/uint128", "Uint128AddSub BitsSetFrom BitsClearedFrom", ""},
	{"encoding/csv/writer", "Write Error", ""},
	{"math/bits/bits",
		`DivPanicOverflow Div32PanicOverflow Div64PanicOverflow DivPanicZero
		Div32PanicZero Div64PanicZero Rem32 Rem32Overflow Rem64 Rem64Overflow
		UintSize LeadingZeros TrailingZeros OnesCount RotateLeft Reverse ReverseBytes Len
		Add64OverflowPanic Sub64OverflowPanic`,
		"AddSubUint AddSubUint32 AddSubUint64 MulDiv MulDiv32 MulDiv64"},
}

// TestGoStdlib runs Go's own Test functions, including their original
// assertions. SCHEDTEST_GO_SRC selects a trusted checkout and more tests.
func TestGoStdlib(t *testing.T) {
	t.Parallel()
	root := os.Getenv("SCHEDTEST_GO_SRC")
	scan := root != ""
	if !scan {
		root = filepath.Join(corpusRoot(t), "src")
	}
	dir, write := goCorpusModule(t)
	// The encoding packages use Go's internal endian helpers. Import
	// the checkout's copy from inside the temporary module.
	order, err := os.ReadFile(filepath.Join(root, "internal/byteorder/byteorder.go"))
	if err != nil {
		t.Fatal(err)
	}
	write("internal/byteorder/byteorder.go", order)
	drivers := make(map[string]*bytes.Buffer)
	total := 0
	add := func(pkg, name string, optional bool) {
		b := drivers[pkg]
		if b == nil {
			b = new(bytes.Buffer)
			b.Write(goCorpusDriver)
			drivers[pkg] = b
		}
		var options string
		switch {
		case pkg == "bytes/reader" && (name == "TestReaderLenSize" || name == "TestReaderCopyNothing"):
			options = ", discardPool"
		case pkg == jsonScanner:
			options = ", sequentialSubtests, scannerPoolConfig"
			if name == "TestIndentErrors" {
				options += ", compareErrors"
			}
		case pkg == wireDecode:
			options = ", sequentialSubtests"
			if slices.Contains(wireErrorTests, strings.TrimPrefix(name, "Test")) {
				options += ", compareErrors"
			}
		case pkg == "sort/search" && name == "TestFind", pkg == "encoding/binary/varint" && name == "TestBufferTooBigWithOverflow":
			options = ", sequentialSubtests"
		}
		addCorpusTest(b, name, optional, options)
		total++
	}

	imp := corpusImporter()
	// The compiler tests share declarations across files. Resolve them
	// together, but don't run unrelated initializers in every scenario.
	const compiler = "cmd/compile/internal/test/testdata"
	required := map[string]string{
		"append": "TestAppend", "array": "TestArray", "assert": "TestTypeAssertion",
		"break": "TestBreakContinue",
		"chan":  "TestChan", "closure": "TestClosure", "compound": "TestCompound",
		"copy": "TestCopy", "divbyzero": "TestDivByZero",
	}
	files := slices.Sorted(maps.Keys(required))
	if scan {
		files = nil
		entries, err := os.ReadDir(filepath.Join(root, compiler))
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			if base, ok := strings.CutSuffix(e.Name(), "_test.go"); ok {
				files = append(files, base)
			}
		}
	}
	code := loadStdlib(t, imp, filepath.Join(root, compiler), files...)
	for i, f := range code.files {
		var tests []string
		pkg := "compiler/" + files[i]
		for _, d := range f.Decls {
			fn, ok := d.(*ast.FuncDecl)
			if !ok || fn.Recv != nil || !strings.HasPrefix(fn.Name.Name, "Test") || fn.Body == nil || len(fn.Body.List) == 0 {
				continue
			}
			tests = append(tests, fn.Name.Name)
			optional := fn.Name.Name != required[files[i]]
			if !optional {
				delete(required, files[i])
			}
			add(pkg, fn.Name.Name, scan && optional)
		}
		if len(tests) > 0 {
			code.extract(t, pkg, tests, write)
		}
	}
	if len(required) > 0 {
		t.Fatalf("missing compiler tests %v", required)
	}

	for _, group := range stdlibTests {
		if group.required == "" && !scan {
			continue
		}
		code := loadStdlib(t, imp, root, group.file)
		// Additional tests can pull in unsupported initializers. Keep
		// them out of the package used for the required comparisons.
		for i, names := range []string{group.required, group.extra} {
			optional := i == 1
			if names == "" || optional && !scan {
				continue
			}
			dir := group.file
			if optional {
				dir += "-extra"
			}
			tests := strings.Fields(names)
			// Go 1.26 uses errors.New instead of the comparable wire error.
			wire := dir == wireDecode && code.pkg.Scope().Lookup("InvalidTextError") != nil
			if wire {
				tests = append(tests, wireErrorTests...)
			}
			if name := newerTests[dir]; name != "" && code.pkg.Scope().Lookup("Test"+name) != nil {
				tests = append(tests, name)
			}
			for j, name := range tests {
				if name != "Test" { // container/heap has a bare Test
					tests[j] = "Test" + name
				}
				add(dir, tests[j], optional)
			}
			if wire {
				fmt.Fprintf(drivers[dir], errorDriver, "InvalidTextError")
			}
			if dir == jsonScanner {
				drivers[dir].WriteString(scannerDriver)
				fmt.Fprintf(drivers[dir], errorDriver, "SyntaxError")
			}
			code.extract(t, dir, tests, write)
		}
	}
	native := runGoCorpus(t, dir, "^Test", total, false, "")
	for pkg, b := range drivers {
		write(filepath.Join(pkg, "schedtest_driver_test.go"), b.Bytes())
	}
	compareGoCorpus(t, dir, "^TestModel_", native, scan)
}

func addCorpusTest(b *bytes.Buffer, name string, optional bool, options string) {
	fmt.Fprintf(b, `
func TestModel_%[1]s(t *testing.T) {
	compareProgram(t, %[2]t, func(s *schedtest.Scenario) {
		s.Go("%[1]s", func(*schedtest.Actor) { %[1]s(t) })
	}%[3]s)
}
`, name, optional, options)
}

// The scanner pool is the only mutable package variable in these tests.
// Name normally collects a stack trace just to annotate failure messages.
const scannerDriver = `
func scannerPoolConfig(cfg *schedtest.ModelConfig) {
	cfg.FreshGlobals = false
	cfg.Pools = map[string]string{"main.scannerPool": schedtest.Replacement(newTestScanner)}
	cfg.Replace["main.Name"] = schedtest.Replacement(caseName)
}

func newTestScanner() any { return &scanner{} }
func caseName(s string) CaseName { return CaseName{Name: s} }
`

// The selected tables compare nil, sentinels and pointers to error
// structs whose fields are all scalars.
const errorDriver = `
func compareErrors(cfg *schedtest.ModelConfig) {
	cfg.Replace["reflect.DeepEqual"] = schedtest.Replacement(equalTestErrors)
}

func equalTestErrors(a, b any) bool {
	x, ok := a.(*%[1]s)
	y, other := b.(*%[1]s)
	if ok && other && x != nil && y != nil {
		return *x == *y
	}
	return a == b
}
`

// Resolve dot imports through the Go command too. The default importer
// can lose the standard library when built with -trimpath.
func corpusImporter() types.Importer {
	return gosource.Importer(".", token.NewFileSet(), nil)
}

type stdlibSource struct {
	fs    *token.FileSet
	files []*ast.File
	src   [][]byte
	pkg   *types.Package
	info  types.Info
	decls map[types.Object]ast.Decl
}

// Some unselected tests need internal imports or other package files.
// Let go/types resolve what it can, then have go test check the result.
func loadStdlib(t *testing.T, imp types.Importer, root string, files ...string) *stdlibSource {
	t.Helper()
	c := &stdlibSource{fs: token.NewFileSet(), decls: make(map[types.Object]ast.Decl)}
	var paths []string
	for _, file := range files {
		paths = append(paths, file+"_test.go")
		// In-package tests can inspect private fields and call unexported helpers.
		switch file {
		case "math/bits/bits":
			paths = append(paths, file+".go", "math/bits/export_test.go")
		case "encoding/csv/writer":
			paths = append(paths, file+".go", "encoding/csv/reader.go")
		case "net/netip/uint128", "container/heap/heap", "container/list/list", "container/ring/ring",
			"encoding/base32/base32", "encoding/base64/base64", "encoding/hex/hex", "encoding/binary/varint",
			"encoding/json/tags", "encoding/json/internal/jsonwire/wire":
			paths = append(paths, file+".go")
		case "bytes/reader":
			paths = append(paths, "bytes/buffer_test.go")
		case "unicode/utf16/utf16":
			paths = append(paths, file+".go", "unicode/utf16/export_test.go")
		case jsonScanner:
			paths = append(paths, file+".go", "encoding/json/indent.go", "encoding/json/encode.go",
				"encoding/json/stream_test.go", "encoding/json/decode_test.go")
		case "encoding/json/encode":
			paths = append(paths, file+".go", "encoding/json/indent.go")
		case wireDecode:
			paths = append(paths, file+".go", "encoding/json/internal/jsonwire/wire.go", "encoding/json/internal/jsonwire/encode.go")
		case "sort/sort":
			paths = append(paths, "sort/export_test.go", "sort/zsortinterface.go")
		}
	}
	for _, file := range paths {
		path := filepath.Join(root, file)
		src, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		// ReverseRange and Heapsort exist only in Go's own sort test
		// binary. Bring their implementations into sort_test with the
		// same sort.Interface that the external tests use.
		if file == "sort/export_test.go" || file == "sort/zsortinterface.go" {
			fs := token.NewFileSet()
			header, err := parser.ParseFile(fs, path, src, parser.PackageClauseOnly)
			if err != nil {
				t.Fatal(err)
			}
			src = append([]byte("package sort_test\nimport . \"sort\"\n"), src[fs.Position(header.Name.End()).Offset:]...)
		}
		f, err := parser.ParseFile(c.fs, path, src, parser.SkipObjectResolution|parser.ParseComments)
		if err != nil {
			t.Fatal(err)
		}
		if file == "math/bits/bits.go" || file == "math/bits/export_test.go" {
			// Keep the test-only DeBruijn64 constant without shadowing the functions under test.
			f.Name.Name = "bits_test"
			f.Decls = slices.DeleteFunc(f.Decls, func(d ast.Decl) bool {
				g, ok := d.(*ast.GenDecl)
				return !ok || g.Tok != token.CONST
			})
		}
		if file == "unicode/utf16/utf16_test.go" {
			// The tests use constants exported only by export_test.go.
			f.Name.Name = "utf16"
			astutil.DeleteNamedImport(c.fs, f, ".", "unicode/utf16")
		}
		c.files = append(c.files, f)
		c.src = append(c.src, src)
	}
	c.info = types.Info{
		Types: map[ast.Expr]types.TypeAndValue{},
		Defs:  map[*ast.Ident]types.Object{}, Uses: map[*ast.Ident]types.Object{},
		Implicits: map[ast.Node]types.Object{},
	}
	cfg := types.Config{Importer: imp, Error: func(error) {}}
	c.pkg, _ = cfg.Check("gocorpus", c.fs, c.files, &c.info)
	for _, f := range c.files {
		for _, d := range f.Decls {
			for node := range ast.Preorder(d) {
				if id, ok := node.(*ast.Ident); ok && c.info.Defs[id] != nil {
					c.decls[c.info.Defs[id]] = d
				}
			}
		}
	}
	return c
}

// A call can change a package variable even when its result goes to
// the blank identifier. Index the call and its arguments. Other parts
// of a table literal may just read unrelated variables.
func (c *stdlibSource) initCalls(d ast.Decl, yield func(ast.Node)) {
	switch d := d.(type) {
	case *ast.FuncDecl:
		if d.Recv == nil && d.Name.Name == "init" {
			yield(d)
		}
	case *ast.GenDecl:
		if d.Tok == token.VAR {
			ast.Inspect(d, func(n ast.Node) bool {
				switch n := n.(type) {
				case *ast.FuncLit:
					return false
				case *ast.CallExpr:
					if !c.info.Types[n.Fun].IsType() {
						yield(n)
						return false
					}
				}
				return true
			})
		}
	}
}

// extract keeps the original bodies, declarations and imports used by
// tests. Object identity distinguishes helpers from shadowing locals.
func (c *stdlibSource) extract(t *testing.T, dir string, tests []string, write func(string, []byte)) {
	t.Helper()
	keep := make(map[ast.Decl]bool)
	imports := make(map[*types.PkgName]bool)
	// Two files can dot-import the same package and use different helpers.
	type dotImport struct {
		file *token.File
		pkg  *types.Package
	}
	dot := make(map[dotImport]bool)
	qualified := make(map[*ast.Ident]bool)
	type useFunc func(*ast.Ident, types.Object)
	var visit func(ast.Node, map[ast.Decl]bool, useFunc)
	visit = func(root ast.Node, seen map[ast.Decl]bool, use useFunc) {
		if root == nil {
			return
		}
		if d, ok := root.(ast.Decl); ok {
			if seen[d] {
				return
			}
			seen[d] = true
		}
		for node := range ast.Preorder(root) {
			if sel, ok := node.(*ast.SelectorExpr); ok {
				qualified[sel.Sel] = true
			}
			id, ok := node.(*ast.Ident)
			if !ok {
				continue
			}
			obj := c.info.Uses[id]
			if obj == nil {
				continue
			}
			use(id, obj)
			if _, imported := obj.(*types.PkgName); imported || obj.Pkg() != c.pkg {
				continue
			}
			visit(c.decls[obj], seen, use)
			// Interface calls need the methods of local concrete types.
			if typ, ok := obj.(*types.TypeName); ok {
				if n, ok := typ.Type().(*types.Named); ok {
					for method := range n.Methods() {
						visit(c.decls[method], seen, use)
					}
				}
			}
		}
	}

	// Index each initializer by the package variables it reaches through
	// helpers. Sharing a helper alone need not pull in benchmark tables.
	inits := make(map[types.Object][]ast.Decl)
	for _, f := range c.files {
		for _, d := range f.Decls {
			seen := make(map[ast.Decl]bool)
			c.initCalls(d, func(root ast.Node) {
				visit(root, seen, func(_ *ast.Ident, obj types.Object) {
					if v, ok := obj.(*types.Var); ok && v.Parent() == c.pkg.Scope() {
						inits[v] = append(inits[v], d)
					}
				})
			})
		}
	}

	// Following a variable back to its init may reveal other variables
	// whose initializers appeared earlier in the file.
	var use useFunc
	use = func(id *ast.Ident, obj types.Object) {
		if name, ok := obj.(*types.PkgName); ok {
			imports[name] = true
		} else if obj.Pkg() != c.pkg {
			if !qualified[id] {
				dot[dotImport{c.fs.File(id.Pos()), obj.Pkg()}] = true
			}
		} else {
			for _, init := range inits[obj] {
				visit(init, keep, use)
			}
		}
	}
	for _, name := range tests {
		fn, ok := c.decls[c.pkg.Scope().Lookup(name)].(*ast.FuncDecl)
		if !ok || fn.Body == nil || len(fn.Body.List) == 0 {
			t.Fatalf("%s: missing test %s", dir, name)
		}
		visit(fn, keep, use)
	}

	for i, f := range c.files {
		if !slices.ContainsFunc(f.Decls, func(d ast.Decl) bool { return keep[d] }) {
			continue
		}
		src := c.src[i]
		var out bytes.Buffer
		out.WriteString("package main\n")
		// The maps tests are in-package but only need exported functions.
		if f.Name.Name == "maps" {
			out.WriteString("import . \"maps\"\n")
		}
		text := func(n ast.Node) []byte {
			return src[c.fs.Position(n.Pos()).Offset:c.fs.Position(n.End()).Offset]
		}
		for _, spec := range f.Imports {
			if p := c.info.PkgNameOf(spec); p != nil && (imports[p] || p.Name() == "." && dot[dotImport{c.fs.File(spec.Pos()), p.Imported()}]) {
				if p.Imported().Path() == "internal/byteorder" {
					out.WriteString("import \"gocorpus/internal/byteorder\"\n")
				} else {
					fmt.Fprintf(&out, "import %s\n", text(spec))
				}
			}
		}
		for _, d := range f.Decls {
			if keep[d] {
				if fn, ok := d.(*ast.FuncDecl); ok && fn.Doc != nil {
					out.Write(text(fn.Doc))
					out.WriteByte('\n')
				}
				out.Write(text(d))
				out.WriteByte('\n')
			}
		}
		write(filepath.Join(dir, filepath.Base(c.fs.Position(f.Pos()).Filename)), out.Bytes())
	}
}

func TestStdlibExtractInit(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	const source = `package fixture
import check "testing"
import "fmt"

// The unselected tests reference declarations in files we omit.
var table = []int{first, twice(0), missingValue}
type counter int
func (counter) unusedMethod() { first++; missing() }
var unusedMethod = counter(0).unusedMethod
var first, second, third int
var _ = initialize(&first)
var unused = initialize(&second)
var _ = func() bool { third = second; return true }()
func initialize(p *int) int { *p = 42; return *p }

var x int
func init() { fill() }
func fill() { x = 1 }

var y int
var z int
func init() { y = 2 }
func init() { z = y }

var w int
var alias = &w
var set = func() { *alias = 3 }
type box[T any] struct{}
func (box[T]) fill() { set() }
func init() {
	for range 1 {
		box[int]{}.fill()
	}
}

func twice(i int) int { return 2*i }
func init() {
	x := twice(4)
	panic(fmt.Sprint(x))
}

func TestValues(t *check.T) {
	if first != 42 || third != 42 {
		t.Fatal(first, third)
	}
	if x != 1 || z != 2 || w != 3 || twice(2) != 4 {
		t.Fatal(x, z, w)
	}
}
`
	if err := os.WriteFile(filepath.Join(root, "fixture_test.go"), []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	dir, write := goCorpusModule(t)
	code := loadStdlib(t, corpusImporter(), root, "fixture")
	code.extract(t, "fixture", []string{"TestValues"}, write)
	runGoCorpus(t, dir, "^TestValues$", 1, false, "")
}

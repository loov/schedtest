package schedtest_test

import (
	"bufio"
	"fmt"
	"go/ast"
	"go/parser"
	"go/scanner"
	"go/token"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"unicode"
)

// The documentation checks keep Markdown in step with the code. Relative
// links and heading anchors must resolve. A Go block that starts with a
// package clause must build and pass as a test file in its own package.
// Put one of these comments on the line just above the fence to change
// that:
//
//	<!-- doccheck: skip -->      the block is a variant of a file in the repo
//	<!-- doccheck: fails -->     the test must fail, as in the README
//	<!-- doccheck: replaces -->  the block holds only functions, which
//	                             replace the functions of the same name in
//	                             the previous complete example in the file
//
// Combine flags with a comma, as in <!-- doccheck: replaces, fails -->.
//
// After a failing example quote its expected failure in a text block.
// Each line must appear in the test output, with durations written as
// (0.00s). The text block can quote part of the log.

var (
	markdownLink = regexp.MustCompile(`\[[^\]]*\]\(([^)\s]+)\)`)
	inlineCode   = regexp.MustCompile("`[^`]*`")
	testDuration = regexp.MustCompile(`\(\d+\.\d+s\)`)
	replayFlag   = regexp.MustCompile(`-schedtest\.replay=(\S+)`)
)

// markdownFiles finds repository Markdown files outside hidden directories,
// test fixtures and vendored dependencies.
func markdownFiles(t *testing.T) []string {
	t.Helper()
	var files []string
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && (strings.HasPrefix(d.Name(), ".") && path != "." || d.Name() == "testdata" || d.Name() == "vendor") {
			return filepath.SkipDir
		}
		if !d.IsDir() && strings.HasSuffix(path, ".md") {
			files = append(files, path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func TestMarkdownFiles(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, dir := range []string{"docs", "vendor/example.com/pkg", "testdata", ".git"} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "README.md"), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if files := markdownFiles(t); !slices.Equal(files, []string{filepath.Join("docs", "README.md")}) {
		t.Fatal(files)
	}
}

// prose returns the paragraphs outside fenced code blocks. Each paragraph
// is joined into one line, so a link wrapped across lines still matches, and
// inline code is removed, so Go index expressions don't look like links.
// Headings stay on their own line.
func prose(text string) []string {
	var paragraphs, lines []string
	flush := func() {
		if len(lines) > 0 {
			paragraphs = append(paragraphs, inlineCode.ReplaceAllString(strings.Join(lines, " "), ""))
			lines = nil
		}
	}
	fenced := false
	for line := range strings.Lines(text) {
		if strings.HasPrefix(line, "```") {
			flush()
			fenced = !fenced
			continue
		}
		line = strings.TrimSpace(line)
		if fenced {
			continue
		}
		heading := strings.HasPrefix(line, "#")
		if line == "" || heading {
			flush()
		}
		if line != "" {
			lines = append(lines, line)
		}
		if heading {
			flush()
		}
	}
	flush()
	return paragraphs
}

// anchor converts a heading to the fragment GitHub generates for it.
func anchor(heading string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(heading) {
		switch {
		case r == ' ':
			b.WriteByte('-')
		case r == '-' || r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(r)
		}
	}
	return b.String()
}

// anchors collects the heading anchors a local link can target.
func anchors(t *testing.T, path string) map[string]bool {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	set := map[string]bool{}
	fenced := false
	for line := range strings.Lines(string(data)) {
		if strings.HasPrefix(line, "```") {
			fenced = !fenced
			continue
		}
		// GitHub keeps the text of inline code in the anchor.
		if h, ok := strings.CutPrefix(line, "#"); ok && !fenced {
			set[anchor(strings.TrimSpace(strings.TrimLeft(h, "#")))] = true
		}
	}
	return set
}

// TestDocLinks checks relative paths and heading fragments in the
// documentation.
func TestDocLinks(t *testing.T) {
	for _, file := range markdownFiles(t) {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range prose(string(data)) {
			for _, m := range markdownLink.FindAllStringSubmatch(line, -1) {
				link := m[1]
				if strings.Contains(link, "://") || strings.HasPrefix(link, "mailto:") {
					continue
				}
				target, fragment, _ := strings.Cut(link, "#")
				path := file
				if target != "" {
					path = filepath.Join(filepath.Dir(file), target)
				}
				info, err := os.Stat(path)
				if err != nil {
					t.Errorf("%s: link %q: %v", file, link, err)
					continue
				}
				if fragment != "" && (info.IsDir() || !strings.HasSuffix(path, ".md") || !anchors(t, path)[fragment]) {
					t.Errorf("%s: link %q: no heading for #%s", file, link, fragment)
				}
			}
		}
	}
}

// snippet records a Go example's source location, package and expected test
// outcome.
type snippet struct {
	file, pkg, code string
	line            int
	fails           bool
	log             string // quoted output that must appear in the failure
}

// snippetPackage returns the declared package of a complete example.
func snippetPackage(code string) string {
	f, err := parser.ParseFile(token.NewFileSet(), "", code, parser.PackageClauseOnly)
	if err != nil {
		return ""
	}
	return f.Name.Name
}

// A malformed package clause still starts a complete example. Use the
// first token so license comments and leading blank lines are harmless.
func startsPackage(code string) bool {
	var scan scanner.Scanner
	file := token.NewFileSet().AddFile("", -1, len(code))
	scan.Init(file, []byte(code), nil, 0)
	_, tok, _ := scan.Scan()
	return tok == token.PACKAGE
}

// goSnippets assembles Go examples from fenced blocks and applies any function
// replacements.
func goSnippets(t *testing.T) []snippet {
	t.Helper()
	var all []snippet
	for _, file := range markdownFiles(t) {
		f, err := os.Open(file)
		if err != nil {
			t.Fatal(err)
		}
		snippets, err := parseSnippets(file, f)
		f.Close()
		if err != nil {
			t.Fatal(err)
		}
		all = append(all, snippets...)
	}
	return all
}

func parseSnippets(file string, f io.Reader) ([]snippet, error) {
	var all []snippet
	var (
		flags   map[string]bool
		prev    string
		cur     *snippet
		base    *snippet // the last complete example, for replaces
		n       int
		waiting = -1 // index of a failing example that may be followed by its log
		log     *strings.Builder
	)
	scan := bufio.NewScanner(f)
	for scan.Scan() {
		n++
		line := scan.Text()
		switch {
		case log != nil && line == "```":
			all[waiting].log = log.String()
			log, waiting = nil, -1
		case log != nil:
			log.WriteString(line + "\n")
		case cur == nil && line == "```go":
			flags = docFlags(prev)
			cur = &snippet{file: file, line: n + 1, fails: flags["fails"]}
			waiting = -1
		case cur != nil && line == "```":
			pkg := snippetPackage(cur.code)
			switch {
			case flags["skip"]:
				cur = nil
			case pkg != "":
				cur.pkg = pkg
				base = cur
			case flags["replaces"]:
				if base == nil {
					return nil, fmt.Errorf("%s:%d: nothing earlier to replace", file, cur.line)
				}
				code, err := replaceFuncs(base.code, cur.code)
				if err != nil {
					return nil, fmt.Errorf("%s:%d: %v", file, cur.line, err)
				}
				cur.code, cur.pkg = code, base.pkg
			case len(flags) != 0 || startsPackage(cur.code):
				return nil, fmt.Errorf("%s:%d: example needs a valid package clause", file, cur.line)
			default:
				cur = nil
			}
			if cur != nil {
				all = append(all, *cur)
				if cur.fails {
					waiting = len(all) - 1
				}
			}
			cur = nil
		case cur != nil:
			cur.code += line + "\n"
		case line == "```text" && waiting >= 0:
			log = new(strings.Builder)
		case strings.HasPrefix(line, "```"):
			waiting = -1
		}
		prev = line
	}
	if err := scan.Err(); err != nil {
		return nil, err
	}
	if cur != nil {
		return nil, fmt.Errorf("%s:%d: unclosed Go example", file, cur.line)
	}
	if log != nil {
		return nil, fmt.Errorf("%s:%d: unclosed example output", file, all[waiting].line)
	}
	return all, nil
}

func TestAnnotatedExamples(t *testing.T) {
	for _, block := range []string{"package 123\n```", "package q", "package q\n```\n```text\nmissing"} {
		doc := "<!-- doccheck: fails -->\n```go\n" + block
		if _, err := parseSnippets("lesson.md", strings.NewReader(doc)); err == nil || !strings.Contains(err.Error(), "lesson.md:3:") {
			t.Errorf("%q: expected source error, got %v", block, err)
		}
	}
	const valid = "```go\nx := 1\n```\n<!-- doccheck: skip -->\n```go\npackage !\n```\n```go\npackage p\n```"
	if got, err := parseSnippets("ok.md", strings.NewReader(valid)); err != nil || len(got) != 1 {
		t.Errorf("valid examples: %v, %v", got, err)
	}
}

// docFlags parses a <!-- doccheck: a, b --> comment.
func docFlags(line string) map[string]bool {
	flags := map[string]bool{}
	body, ok := strings.CutPrefix(strings.TrimSpace(line), "<!-- doccheck:")
	if !ok {
		return flags
	}
	for flag := range strings.SplitSeq(strings.TrimSuffix(body, "-->"), ",") {
		flags[strings.TrimSpace(flag)] = true
	}
	return flags
}

// replaceFuncs swaps each function in part for the function of the same
// name in base, keeping the rest of base as written.
func replaceFuncs(base, part string) (string, error) {
	const prefix = "package p\n"
	fset := token.NewFileSet()
	baseFile, err := parser.ParseFile(fset, "base.go", base, parser.ParseComments)
	if err != nil {
		return "", err
	}
	partFile, err := parser.ParseFile(fset, "part.go", prefix+part, parser.ParseComments)
	if err != nil {
		return "", err
	}
	key := func(fn *ast.FuncDecl) string {
		if fn.Recv == nil || len(fn.Recv.List) != 1 {
			return fn.Name.Name
		}
		typ := ast.Unparen(fn.Recv.List[0].Type)
		if star, ok := typ.(*ast.StarExpr); ok {
			typ = ast.Unparen(star.X)
		}
		switch x := typ.(type) {
		case *ast.IndexExpr:
			typ = x.X
		case *ast.IndexListExpr:
			typ = x.X
		}
		if id, ok := typ.(*ast.Ident); ok {
			return id.Name + "." + fn.Name.Name
		}
		return fn.Name.Name
	}
	span := func(fn *ast.FuncDecl) (int, int) {
		start := fn.Pos()
		if fn.Doc != nil {
			start = fn.Doc.Pos()
		}
		return fset.Position(start).Offset, fset.Position(fn.End()).Offset
	}
	funcs := map[string]*ast.FuncDecl{}
	for _, d := range baseFile.Decls {
		if fn, ok := d.(*ast.FuncDecl); ok {
			funcs[key(fn)] = fn
		}
	}
	// edit describes a byte range to replace with a later example's function.
	type edit struct {
		start, end int
		text       string
	}
	var edits []edit
	for _, d := range partFile.Decls {
		fn, ok := d.(*ast.FuncDecl)
		if !ok {
			return "", fmt.Errorf("a replacing block may only declare functions")
		}
		old := funcs[key(fn)]
		if old == nil {
			return "", fmt.Errorf("no %s to replace", key(fn))
		}
		delete(funcs, key(fn))
		start, end := span(fn)
		oldStart, oldEnd := span(old)
		edits = append(edits, edit{oldStart, oldEnd, (prefix + part)[start:end]})
	}
	slices.SortFunc(edits, func(a, b edit) int { return b.start - a.start })
	for _, e := range edits {
		base = base[:e.start] + e.text + base[e.end:]
	}
	return base, nil
}

// docModule writes a module that replaces schedtest with this checkout
// and reuses its requirements, so the go command needs no network.
func docModule(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(".")
	if err != nil {
		t.Fatal(err)
	}
	gomod, err := os.ReadFile("go.mod")
	if err != nil {
		t.Fatal(err)
	}
	gosum, err := os.ReadFile("go.sum")
	if err != nil {
		t.Fatal(err)
	}
	_, requires, _ := strings.Cut(string(gomod), "\nrequire")
	dir := t.TempDir()
	mod := fmt.Sprintf("module doccheck\n\ngo 1.27.0\n\nrequire github.com/loov/schedtest v0.0.0\n\nreplace github.com/loov/schedtest => %q\n\nrequire%s", root, requires)
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte(mod), 0o666); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "go.sum"), gosum, 0o666); err != nil {
		t.Fatal(err)
	}
	return dir
}

// goTest runs go test in an example module and returns its combined output.
func goTest(dir string, args ...string) (string, error) {
	cmd := exec.Command("go", append([]string{"test", "-count=1"}, args...)...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOFLAGS=-mod=mod", "GOPROXY=off", "GOWORK=off")
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// TestDocExamples builds the documented programs and checks their expected
// successes and failures.
func TestDocExamples(t *testing.T) {
	if testing.Short() {
		t.Skip("builds every documented example")
	}
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip(err)
	}
	// Examples use disposable module paths. Other callers of goTest
	// exercise the binary cache and select their own cache directory.
	t.Setenv("SCHEDTEST_SSA_CACHE", "off")
	dir := docModule(t)
	snippets := goSnippets(t)
	if len(snippets) == 0 {
		t.Fatal("found no complete Go examples")
	}
	for i, s := range snippets {
		pkg := fmt.Sprintf("./s%d", i)
		if err := os.Mkdir(filepath.Join(dir, pkg), 0o777); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, pkg, s.pkg+"_test.go"), []byte(s.code), 0o666); err != nil {
			t.Fatal(err)
		}
		t.Run(fmt.Sprintf("%s:%d", s.file, s.line), func(t *testing.T) {
			out, err := goTest(dir, pkg)
			switch {
			case strings.Contains(out, "[build failed]") || strings.Contains(out, "[setup failed]"):
				t.Fatalf("does not build:\n%s", out)
			case s.fails && err == nil:
				t.Fatalf("passed, but the docs say it fails:\n%s", out)
			case s.fails && (!strings.Contains("\n"+out, "\n--- FAIL: ") || strings.TrimSpace(s.log) == ""):
				t.Fatalf("expected a failed test and a quoted failure in the docs:\n%s", out)
			case !s.fails && err != nil:
				t.Fatalf("failed:\n%s", out)
			}
			normalized := testDuration.ReplaceAllString(out, "(0.00s)")
			for line := range strings.Lines(s.log) {
				if !strings.Contains(normalized, strings.TrimRight(line, "\n")) {
					t.Errorf("output does not contain the quoted line\n%s\noutput:\n%s", line, out)
				}
			}
			if s.file == "README.md" && s.fails {
				checkReadmeFailure(t, dir, pkg, out)
			}
		})
	}
}

// checkReadmeFailure compares the README's failing counter with the
// replay command it suggests and the log quoted in the README and the
// replay guide.
func checkReadmeFailure(t *testing.T, dir, pkg, out string) {
	m := replayFlag.FindStringSubmatch(out)
	if m == nil {
		t.Fatalf("no replay flag in the output:\n%s", out)
	}
	// Quote the failure containing the replay. Run prints the
	// child's report inside the host failure, after the build or cache log.
	var log []string
	var indent string
	for line := range strings.Lines(out) {
		trimmed := strings.TrimLeft(line, " \t")
		start := strings.HasPrefix(trimmed, "--- FAIL: ")
		if start {
			indent = line[:len(line)-len(trimmed)]
			log = nil
		}
		if start || len(log) > 0 {
			log = append(log, strings.TrimSuffix(strings.TrimPrefix(line, indent), "\n"))
		}
		if strings.Contains(line, m[0]) {
			break
		}
	}
	quoted := testDuration.ReplaceAllString(strings.Join(log, "\n"), "(0.00s)")
	for _, file := range []string{"README.md", "docs/replay.md"} {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(data), "-args "+m[0]+"\n") {
			t.Errorf("%s does not suggest -args %s", file, m[0])
		}
		if !strings.Contains(string(data), "```text\n"+quoted+"\n```") {
			t.Errorf("%s does not quote the current log:\n%s", file, quoted)
		}
	}

	replayed, err := goTest(dir, "-run", "^TestCounter$", pkg, "-args", m[0])
	if err == nil || !strings.Contains(replayed, "invariant failed") {
		t.Errorf("replaying %s did not reproduce the failure:\n%s", m[1], replayed)
	}
}

func TestReplaceGenericMethods(t *testing.T) {
	const base = `package p
func (*One[A]) Read() { first() }
func (Two[A,B]) Read() { second() }
func Read() { third() }`
	got, err := replaceFuncs(base, "func (*One[T]) Read() { replaced() }")
	if err != nil || strings.Contains(got, "first()") || !strings.Contains(got, "third()") {
		t.Fatal(got, err)
	}
}

func TestReplaceDuplicate(t *testing.T) {
	const base = "package p\nfunc (*One[A]) Read() { first() }"
	if _, err := replaceFuncs(base, "func (One[B]) Read() {}\nfunc (*One[C]) Read() {}"); err == nil {
		t.Fatal("replaced the same declaration twice")
	}
}

func TestSnippetPackage(t *testing.T) {
	for code, want := range map[string]string{"package queue // example": "queue", "package\tqueue  ": "queue", "\npackage queue": "queue", "q := 1": ""} {
		if got := snippetPackage(code); got != want {
			t.Errorf("%q: got %q, want %q", code, got, want)
		}
	}
}

func TestUnannotatedExamples(t *testing.T) {
	for _, block := range []string{"package 123\n```", "// comment\npackage !\n```", "package q", "x := 1"} {
		if _, err := parseSnippets("lesson.md", strings.NewReader("```go\n"+block)); err == nil || !strings.Contains(err.Error(), "lesson.md:2:") {
			t.Errorf("%q: expected source error, got %v", block, err)
		}
	}
}

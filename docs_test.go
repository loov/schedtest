package schedtest_test

import (
	"bufio"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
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
//	<!-- doccheck: skip -->   the block is a variant of a file in the repo
//	<!-- doccheck: fails -->  the test must fail, as in the README
//
// When the next fenced block after a failing example is a text block, each
// of its lines must appear in the test output, with durations written as
// (0.00s). The text block can quote part of the log.

var (
	markdownLink = regexp.MustCompile(`\[[^\]]*\]\(([^)\s]+)\)`)
	inlineCode   = regexp.MustCompile("`[^`]*`")
	testDuration = regexp.MustCompile(`\(\d+\.\d+s\)`)
	replayFlag   = regexp.MustCompile(`-schedtest\.replay=(\S+)`)
)

func markdownFiles(t *testing.T) []string {
	t.Helper()
	var files []string
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && (strings.HasPrefix(d.Name(), ".") && path != "." || d.Name() == "testdata") {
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

// prose returns the lines outside fenced code blocks, with inline code
// removed, so that Go index expressions don't look like links.
func prose(text string) []string {
	var lines []string
	fenced := false
	for line := range strings.Lines(text) {
		if strings.HasPrefix(line, "```") {
			fenced = !fenced
			continue
		}
		if !fenced {
			lines = append(lines, inlineCode.ReplaceAllString(line, ""))
		}
	}
	return lines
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

func anchors(t *testing.T, path string) map[string]bool {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	set := map[string]bool{}
	for _, line := range prose(string(data)) {
		if h, ok := strings.CutPrefix(line, "#"); ok {
			set[anchor(strings.TrimSpace(strings.TrimLeft(h, "#")))] = true
		}
	}
	return set
}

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

type snippet struct {
	file, pkg, code string
	line            int
	fails           bool
	log             string // quoted output that must appear in the failure
}

func goSnippets(t *testing.T) []snippet {
	t.Helper()
	var all []snippet
	for _, file := range markdownFiles(t) {
		f, err := os.Open(file)
		if err != nil {
			t.Fatal(err)
		}
		var (
			marker, prev string
			cur          *snippet
			n            int
			waiting      = -1 // index of a failing example that may be followed by its log
			log          *strings.Builder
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
				marker = strings.TrimSpace(prev)
				cur = &snippet{file: file, line: n + 1, fails: marker == "<!-- doccheck: fails -->"}
				waiting = -1
			case cur != nil && line == "```":
				first, _, _ := strings.Cut(cur.code, "\n")
				if pkg, ok := strings.CutPrefix(first, "package "); ok && marker != "<!-- doccheck: skip -->" {
					cur.pkg = pkg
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
		f.Close()
		if err := scan.Err(); err != nil {
			t.Fatal(err)
		}
	}
	return all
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
	mod := fmt.Sprintf("module doccheck\n\ngo 1.26.0\n\nrequire github.com/loov/schedtest v0.0.0\n\nreplace github.com/loov/schedtest => %s\n\nrequire%s", root, requires)
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte(mod), 0o666); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "go.sum"), gosum, 0o666); err != nil {
		t.Fatal(err)
	}
	return dir
}

func goTest(dir string, args ...string) (string, error) {
	cmd := exec.Command("go", append([]string{"test", "-count=1"}, args...)...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOFLAGS=-mod=mod", "GOPROXY=off", "GOWORK=off")
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func TestDocExamples(t *testing.T) {
	if testing.Short() {
		t.Skip("builds every documented example")
	}
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip(err)
	}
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
			case !s.fails && err != nil:
				t.Fatalf("failed:\n%s", out)
			}
			normalized := testDuration.ReplaceAllString(out, "(0.00s)")
			for line := range strings.Lines(s.log) {
				if !strings.Contains(normalized, strings.TrimRight(line, "\n")) {
					t.Errorf("output does not contain the quoted line\n%s\noutput:\n%s", line, out)
				}
			}
			if s.file == "README.md" {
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
	var log []string
	for line := range strings.Lines(out) {
		if strings.HasPrefix(line, "--- FAIL") || len(log) > 0 {
			log = append(log, strings.TrimRight(line, "\n"))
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

package modeltest

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/loov/schedtest"
	"github.com/loov/schedtest/internal/compiler"
)

// FuzzRunnerAgreement builds a test binary with both forms of generated code
// for each seed. Go's fuzzer can shrink the program bytes on disagreement.
func FuzzRunnerAgreement(f *testing.F) {
	f.Add([]byte{1, 2, 3, 4})
	f.Add([]byte{16, 8, 7, 255})
	f.Setenv("GOFLAGS", "-mod=mod")
	f.Fuzz(func(t *testing.T, code []byte) {
		var input [4]byte
		copy(input[:], code)
		dir := t.TempDir()
		root, err := filepath.Abs("../..")
		if err != nil {
			t.Fatal(err)
		}
		read := func(name string) string {
			b, err := os.ReadFile(filepath.Join("testdata/agreement", name))
			if err != nil {
				t.Fatal(err)
			}
			return string(b)
		}
		write := func(name, data string) string {
			path := filepath.Join(dir, name)
			if err := os.WriteFile(path, []byte(data), 0600); err != nil {
				t.Fatal(err)
			}
			return path
		}
		write("go.mod", fmt.Sprintf("module agreement\n\ngo 1.26.0\nrequire github.com/loov/schedtest v0.0.0\nreplace github.com/loov/schedtest => %q\n", root))
		expr := func(x byte) string { return fmt.Sprintf("n %c %d", "+-*^|&"[int(x)%6], x/6) }
		program := strings.NewReplacer("n + 3", expr(input[0]), "n - 4", expr(input[1]), "x + 1", fmt.Sprintf("x + %d", input[2]), "x + 2", fmt.Sprintf("x + %d", input[3])).Replace(read("program_test.go"))
		path := write("program_test.go", program)
		if err := (compiler.Options{Tests: true}).Generate(dir, filepath.Join(dir, "plan_test.go")); err != nil {
			t.Fatal(err)
		}
		blocks, n, err := schedtest.GenerateBlocks(dir, []string{path})
		if err != nil || n == 0 {
			t.Fatal(err, n)
		}
		write("blocks_test.go", string(blocks))
		write("compare_test.go", read("compare_test.go"))
		cmd := exec.Command("go", "test", "-count=1", ".")
		cmd.Dir = dir
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s\n%s", err, output, program)
		}
	})
}

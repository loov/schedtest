package modeltest

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/loov/schedtest"
	"github.com/loov/schedtest/internal/compiler"
)

// FuzzRunnerAgreement compares each seed against native Go before
// building any legacy code. The ordinary suite also compares the older
// runners with the same oracle. Go can shrink a disagreeing input.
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
		write("compare_test.go", read("compare_test.go"))
		run := func(test string, flags ...string) {
			t.Helper()
			args := []string{"test", "-count=1", "-json", "-run=^" + test + "$"}
			args = append(args, flags...)
			cmd := exec.CommandContext(t.Context(), "go", append(args, ".")...)
			cmd.Dir = dir
			output, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("%v\n%s\n%s", err, output, program)
			}
			// A renamed or skipped fixture can make go test succeed without
			// exercising the seed. Require the selected test's own result.
			for line := range bytes.Lines(output) {
				var event struct{ Test, Action string }
				if json.Unmarshal(line, &event) == nil && event.Test == test && event.Action == "pass" {
					return
				}
			}
			t.Fatalf("%s did not pass for seed %x\n%s", test, input, output)
		}
		run("TestCompiledAgreement", "-tags=schedtest_compiledonly")
		if !useInterpreter {
			return
		}
		if err := (compiler.Options{Tests: true}).Generate(dir, filepath.Join(dir, "plan_test.go")); err != nil {
			t.Fatal(err)
		}
		blocks, n, err := schedtest.GenerateBlocks(dir, []string{path})
		if err != nil || n == 0 {
			t.Fatal(err, n)
		}
		write("blocks_test.go", string(blocks))
		write("legacy_test.go", read("legacy_test.go"))
		run("TestAgreement")
	})
}

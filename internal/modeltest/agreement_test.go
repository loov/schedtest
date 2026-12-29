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
)

// FuzzRunnerAgreement compares each seed against native Go. Go can
// shrink a disagreement without first building a second compiler.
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
		write := func(name, data string) {
			path := filepath.Join(dir, name)
			if err := os.WriteFile(path, []byte(data), 0600); err != nil {
				t.Fatal(err)
			}
		}
		write("go.mod", fmt.Sprintf("module agreement\n\ngo 1.26.0\nrequire github.com/loov/schedtest v0.0.0\nreplace github.com/loov/schedtest => %q\n", root))
		expr := func(x byte) string { return fmt.Sprintf("n %c %d", "+-*^|&"[int(x)%6], x/6) }
		program := strings.NewReplacer("n + 3", expr(input[0]), "n - 4", expr(input[1]), "x + 1", fmt.Sprintf("x + %d", input[2]), "x + 2", fmt.Sprintf("x + %d", input[3])).Replace(read("program_test.go"))
		write("program_test.go", program)
		write("compare_test.go", read("compare_test.go"))
		const test = "TestCompiledAgreement"
		cmd := exec.CommandContext(t.Context(), "go", "test", "-count=1", "-json", "-tags=schedtest_compiledonly", "-run=^"+test+"$", ".")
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
	})
}

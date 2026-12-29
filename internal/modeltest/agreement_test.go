package modeltest

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

//go:embed testdata/agreement/program.go.txt
var agreementProgram string

//go:embed testdata/agreement/compare_test.go
var agreementCheck string

// FuzzRunnerAgreement compares each seed against native Go. Go can
// shrink a disagreement without first building a second compiler.
func FuzzRunnerAgreement(f *testing.F) {
	f.Add([]byte{1, 2, 3, 4})
	f.Add([]byte{16, 8, 7, 255})
	f.Fuzz(func(t *testing.T, code []byte) {
		var input [4]byte
		copy(input[:], code)
		dir := t.TempDir()
		root, err := filepath.Abs("../..")
		if err != nil {
			t.Fatal(err)
		}
		write := func(name, data string) {
			path := filepath.Join(dir, name)
			if err := os.WriteFile(path, []byte(data), 0600); err != nil {
				t.Fatal(err)
			}
		}
		write("go.mod", fmt.Sprintf("module agreement\n\ngo 1.26.0\nrequire github.com/loov/schedtest v0.0.0\nreplace github.com/loov/schedtest => %q\n", root))
		expr := func(x byte) string { return fmt.Sprintf("n %c %d", "+-*^|&"[int(x)%6], x/6) }
		program := fmt.Sprintf(agreementProgram, input[2], expr(input[0]), input[3], expr(input[1]))
		write("program_test.go", program)
		write("compare_test.go", agreementCheck)
		const test = "TestCompiledAgreement"
		cmd := exec.CommandContext(t.Context(), "go", "test", "-mod=mod", "-count=1", "-json", "-run=^"+test+"$", ".")
		cmd.Dir = dir
		cmd.Env = moduleEnv(cmd)
		output, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%v\n%s\n%s", err, output, program)
		}
		if missing := missingPass(output, test); missing != "" {
			t.Fatalf("%s did not pass for seed %x\n%s", missing, input, output)
		}
	})
}

// A renamed, filtered or skipped fixture can make go test succeed
// without exercising the seed. Require each selected test's own result.
func missingPass(output []byte, tests ...string) string {
	passed := make(map[string]bool)
	for line := range bytes.Lines(output) {
		var event struct{ Test, Action string }
		if json.Unmarshal(line, &event) == nil && event.Action == "pass" {
			passed[event.Test] = true
		}
	}
	for _, test := range tests {
		if !passed[test] {
			return test
		}
	}
	return ""
}

func TestProbePasses(t *testing.T) {
	const pass = `{"Test":"TestTimed","Action":"pass"}` + "\n"
	for suffix, want := range map[string]string{
		`{"Action":"pass"}`:                    "TestProbe",
		`{"Test":"TestProbe","Action":"skip"}`: "TestProbe",
		`{"Test":"TestProbe","Action":"pass"}`: "",
	} {
		if got := missingPass([]byte(pass+suffix), "TestTimed", "TestProbe"); got != want {
			t.Errorf("%s: missing %q, want %q", suffix, got, want)
		}
	}
}

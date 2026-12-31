package schedtest

import (
	"go/token"
	"os"
	"path/filepath"
	"testing"
)

func TestRetrySourceLine(t *testing.T) {
	p := &modelExecution{compiledProgram: &compiledProgram{}}
	pos := token.Position{Filename: filepath.Join(t.TempDir(), "late.go"), Line: 1}
	if got := p.sourceAt(pos); got != "" {
		t.Fatal(got)
	}
	if err := os.WriteFile(pos.Filename, []byte("package late\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if got := p.sourceAt(pos); got != "package late" {
		t.Errorf("retry read %q", got)
	}
}

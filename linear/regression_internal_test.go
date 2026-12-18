package linear

import (
	"io"
	"strings"
	"testing"
)

// TestRegressionSelfImport rejects a regression for package linear, which
// would import itself.
func TestRegressionSelfImport(t *testing.T) {
	type point struct{ X int }
	err := Case[point, int]{}.WriteRegression(io.Discard, "linear", "TestX", "spec", nil)
	if err == nil || !strings.Contains(err.Error(), "package linear") {
		t.Fatal(err)
	}
}

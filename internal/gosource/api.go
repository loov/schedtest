package gosource

// Scenario and Actor are shared by both runners. Go objects and method
// receivers refer to the native package even in a file that imports
// only schedtest or native.
const (
	SchedtestPath = "github.com/loov/schedtest"
	NativePath    = SchedtestPath + "/native"
	MachinePath   = SchedtestPath + "/machine"
	SearchPath    = SchedtestPath + "/internal/search"
)

// IsRunner reports whether path supplies the scheduling API. Scenario
// packages in the same module still need ordinary source analysis.
func IsRunner(path string) bool {
	switch path {
	case SchedtestPath, NativePath, MachinePath, SearchPath:
		return true
	}
	return false
}

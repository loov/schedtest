package schedtest

// WorkspaceCapacity reports idle backing capacity for one search layout.
// This is separate from allocated bytes per search and live model data.
func WorkspaceCapacity[S comparable](m Machine[S], compact bool) int {
	held := m.execution.scratch().Retained()
	if compact {
		return held.CompactBytes
	}
	return held.CopyBytes
}

func RejectedSwap(err error) int {
	if v, ok := err.(swapViolation); ok {
		return v.left
	}
	return -1
}

// An anonymous setup inside a test has no package-level Go name.
// Use the physical setup address from the compiler, even for a line directive.
func CompileLiteral(cfg ModelConfig, source string, offset int, input ...any) (Machine[ModelState], error) {
	root := compiledRoot{code: &generatedBlocks, source: source, offset: offset, inputs: len(input)}
	var value any
	if len(input) == 1 {
		value = input[0]
	}
	return cfg.prepareMachine(nil, value, &root, nil, nil)
}

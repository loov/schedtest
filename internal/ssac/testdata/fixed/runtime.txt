package schedtest

import "unsafe"

// WorkspaceCapacity reports idle backing capacity for one search layout.
// This is separate from allocated bytes per search and live model data.
func WorkspaceCapacity[S comparable](m Machine[S], compact bool) int {
	c := m.execution.scratch()
	if c == nil {
		return 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if compact {
		return cap(c.compact.slots)*int(unsafe.Sizeof(int(0))) + cap(c.compact.rows)*4
	}
	if c.copies == nil {
		return 0
	}
	return cap(c.copies.slots)*4 + cap(c.copies.keys)*int(unsafe.Sizeof(m.Initial))
}

func RejectedSwap(err error) int {
	if v, ok := err.(swapViolation); ok {
		return v.left
	}
	return -1
}

func EntryLabel(m Machine[ModelState], s ModelState, id int) string {
	label, ok := m.model.nativeStep(s, id)
	if !ok {
		panic("missing native entry")
	}
	return label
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

const CallbackSlots = callbackSlots

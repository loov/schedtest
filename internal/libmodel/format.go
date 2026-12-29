package libmodel

import (
	"errors"
	"fmt"
)

// The model formats fmt operands itself until one is an error of a
// custom type. It then runs these functions, which replace each such
// operand with the text from its Error method. fmt prints an error and
// its text the same way for the verbs the model allows here.

// customOperand checks that fmt would call Error with this verb.
func customOperand(err error, verb byte, sprint bool) bool { return false }

type printMode int

const (
	formatted printMode = iota
	sprint
	sprintln
)

// errorOperands returns a copy of a with custom errors replaced by their
// Error text.
func errorOperands(a []any, verbs string, mode printMode) []any {
	text := make([]any, len(a))
	for i, x := range a {
		text[i] = x
		if err, ok := x.(error); ok {
			var verb byte
			if mode != formatted {
				verb = 'v'
			} else if i < len(verbs) {
				verb = verbs[i]
				if verb == 0 {
					continue
				} // width or precision
			}
			if customOperand(err, verb, mode == sprint) {
				if mode == sprint || verb == 'w' {
					// Sprint needs a non-string for spacing. Preserve the
					// error type at %w even if a later method changes a.
					text[i] = errors.New(err.Error())
				} else {
					text[i] = err.Error()
				}
			} else if _, joined := err.(interface{ Unwrap() []error }); joined {
				// A later Error can mutate the slice returned by Unwrap.
				text[i] = errors.New(err.Error())
			}
		}
	}
	return text
}

// errorf formats text and wraps the operand of a that the %w in format
// names.
func errorf(format string, text, a []any) error { return nil }

// Errorf runs in place of fmt.Errorf.
func Errorf(format string, a []any, verbs string) error {
	return errorf(format, errorOperands(a, verbs, formatted), a)
}

// sprintf formats frozen text using the original argument types.
func sprintf(format string, text, a []any) string { return "" }

// Sprintf runs in place of fmt.Sprintf.
func Sprintf(format string, a []any, verbs string) string {
	return sprintf(format, errorOperands(a, verbs, formatted), a)
}

// Sprint runs in place of fmt.Sprint for a replaced syscall.Errno.Error.
func Sprint(a ...any) string { return fmt.Sprint(errorOperands(a, "", sprint)...) }

// Sprintln runs in place of fmt.Sprintln.
func Sprintln(a ...any) string { return fmt.Sprintln(errorOperands(a, "", sprintln)...) }

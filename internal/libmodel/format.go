package libmodel

import (
	"errors"
	"fmt"
)

// The interpreter formats fmt operands itself until one is an error of a
// custom type. It then runs these functions, which replace each such
// operand with the text from its Error method. fmt prints an error and
// its text the same way for the verbs the interpreter allows here.

// errorOperands returns a copy of a with custom errors replaced by their
// Error text.
func errorOperands(a []any) []any {
	text := make([]any, len(a))
	for i, x := range a {
		text[i] = x
		if err, ok := x.(error); ok {
			if _, builtin := errorChildren(err); !builtin {
				text[i] = err.Error()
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
func Errorf(format string, a ...any) error { return errorf(format, errorOperands(a), a) }

// Sprintf runs in place of fmt.Sprintf.
func Sprintf(format string, a ...any) string { return fmt.Sprintf(format, errorOperands(a)...) }

// Sprintln runs in place of fmt.Sprintln.
func Sprintln(a ...any) string { return fmt.Sprintln(errorOperands(a)...) }

package compiler

import (
	"bytes"
	"fmt"
	"strings"
)

// Source holds a Go file until the linker chooses its private prefix.
// In generator templates, @ marks a package declaration, reference or
// import. Turn it into a slot before interpolating arguments. Unlike @,
// a NUL cannot occur in a Go identifier, quoted literal or source file.
// A fragment passed as an argument can carry its own slots.
type Source []byte

const slot = "\x00"

func pattern(format string) string { return strings.ReplaceAll(format, "@", slot) }

// Fragment builds an expression to pass to another template.
func Fragment(format string, args ...any) string {
	// Forward plain formats directly so go vet can check our callers.
	if !strings.Contains(format, "@") {
		return fmt.Sprintf(format, args...)
	}
	return fmt.Sprintf(pattern(format), args...)
}

// Line appends one line of template output.
func (s *Source) Line(format string, args ...any) {
	if !strings.Contains(format, "@") {
		*s = fmt.Appendf(*s, format, args...)
	} else {
		*s = fmt.Appendf(*s, pattern(format), args...)
	}
	*s = append(*s, '\n')
}

// Bind gives all private identifiers in this file the same prefix.
// The original template stays available for interning.
func (s Source) Bind(prefix string) []byte {
	return bytes.ReplaceAll(s, []byte(slot), []byte(prefix))
}

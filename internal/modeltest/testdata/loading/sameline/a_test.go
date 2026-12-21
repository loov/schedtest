package sameline

import "testing"

func TestFunc1(t *testing.T) { func1() }

// func1 shares its name and line with the literal in b_test.go. The two
// must stay on the same line of their files, so move both or neither when
// editing.
func func1() {}

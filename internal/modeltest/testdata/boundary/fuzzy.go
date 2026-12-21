package boundary

// Matches counts the calls of FuzzyMatch and TestMatch.
var Matches int

// FuzzyMatch has a name that go test does not take for a fuzz target.
func FuzzyMatch() { Matches++ }

// TestMatch has the name of a test, but is not in a test file.
func TestMatch() { Matches++ }

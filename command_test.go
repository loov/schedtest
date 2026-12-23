package schedtest

import "testing"

func TestBlockedLegacySignature(t *testing.T) {
	a := Violation(directiveWait + "first")
	b := Violation(directiveWait + "second")
	if oldSignature(a) == oldSignature(b) {
		t.Fatal(oldSignature(a))
	}
}

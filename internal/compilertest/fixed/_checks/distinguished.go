package fixed

import "testing"

func checkCompiled(t *testing.T) {
	m := machineSSA()
	if m.Canonical != nil || m.Representative != nil {
		t.Fatal("worker index distinguishes the actors")
	}
}

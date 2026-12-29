package modeltest

import (
	"strings"
	"testing"

	st "github.com/loov/schedtest"
)

func checkCompiled(t *testing.T) {
	m := machineSSA()
	if _, err := m.Explore(st.Options{}); err == nil || !strings.Contains(err.Error(), misuseSSA) {
		t.Fatal(err)
	}
}

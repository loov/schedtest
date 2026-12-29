package schedtest

import "testing"

func TestBlockKeyScope(t *testing.T) {
	runGoTests(t, "internal/ssac/testdata/blockkey", "TestBlockKey")
}

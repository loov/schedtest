package schedtest

import (
	"bytes"
	"regexp"
	"strconv"
	"testing"

	"github.com/loov/schedtest/internal/gosource"
)

// TestGenerateBlocksIgnoresRegistered keeps generated code independent of
// the blocks already linked into the running binary.
func TestGenerateBlocksIgnoresRegistered(t *testing.T) {
	meta, err := gosource.List(".")
	if err != nil {
		t.Fatal(err)
	}
	paths, err := meta.TestFiles("model_bytes_test.go")
	if err != nil {
		t.Fatal(err)
	}
	before, n, err := GenerateBlocks(".", paths)
	if err != nil || n == 0 {
		t.Fatal(n, err)
	}
	m := regexp.MustCompile(`RegisterBlock\(("(?:[^"\\]|\\.)*")`).FindSubmatch(before)
	key, err := strconv.Unquote(string(m[1]))
	if err != nil {
		t.Fatal(err)
	}
	registered := haveBlocks.Load()
	RegisterBlock(key, func(*Executor, *int, []int64, []int64) { panic("unreachable") })
	t.Cleanup(func() {
		compiled.Delete(key)
		haveBlocks.Store(registered)
	})
	after, _, err := GenerateBlocks(".", paths)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("%v\n%s", err, after)
	}
}

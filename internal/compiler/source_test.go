package compiler

import (
	"strconv"
	"testing"
)

func TestSourceNamespace(t *testing.T) {
	const payload = "@worldSSA @st.\x00 %s"
	var src Source
	src.Line("type @worldSSA = %s", "worldSSA")
	src.Line("var @label = %s", Fragment("@show(%q)", payload))
	for _, prefix := range []string{"test0_", "test1_", ""} {
		want := "type " + prefix + "worldSSA = worldSSA\nvar " + prefix + "label = " + prefix + "show(" + strconv.Quote(payload) + ")\n"
		if got := string(src.Bind(prefix)); got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	}
}

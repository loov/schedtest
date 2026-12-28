package schedtest

import "testing"

func TestStudyAssertionWrites(t *testing.T) {
	const dir = "internal/ssac/testdata/selectcase"
	studyRun(t, dir, "go", "test", "-count=1", "-run", "^TestModelAssertionWrites$", ".")
	guardBoundary(t, map[string]string{})
	studyRun(t, dir, "go", "test", "-count=1", "-run", "^TestAssertionWrites$", ".")
}

func TestStudySharedChannels(t *testing.T) {
	const dir = "internal/ssac/testdata/selectcase"
	pkg := studyPackage(t, dir)
	t.Run("close", func(t *testing.T) { checkSharedLoop(t, dir, pkg.Func("SharedClose"), 17, 25, 10, 20) })
	t.Run("send", func(t *testing.T) { checkSharedLoop(t, dir, pkg.Func("SharedSend"), 13, 19, 7, 18) })
	t.Run("callback", func(t *testing.T) {
		fn := pkg.Func("SharedCallbackClose")
		checkFixedGraph(t, dir, fn, 12, 16, 6, 6)
		checkSharedLoop(t, dir, fn, 55, 89, 37, 406)
	})
}

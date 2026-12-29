package schedtest

import "testing"

func TestCompiledAssertionWrites(t *testing.T) {
	const dir = "internal/ssac/testdata/selectcase"
	runTestCommand(t, dir, "go", "test", "-count=1", "-run", "^TestModelAssertionWrites$", ".")
	setTestOverlay(t, map[string]string{})
	runTestCommand(t, dir, "go", "test", "-count=1", "-run", "^TestAssertionWrites$", ".")
}

func TestCompiledSharedChannels(t *testing.T) {
	const dir = "internal/ssac/testdata/selectcase"
	pkg := loadTestPackage(t, dir)
	t.Run("close", func(t *testing.T) { checkSharedLoop(t, dir, pkg.Func("SharedClose"), 17, 25, 10, 20) })
	t.Run("send", func(t *testing.T) { checkSharedLoop(t, dir, pkg.Func("SharedSend"), 13, 19, 7, 18) })
	t.Run("callback", func(t *testing.T) {
		fn := pkg.Func("SharedCallbackClose")
		checkFixedGraph(t, dir, fn, 12, 16, 6, 6)
		checkSharedLoop(t, dir, fn, 55, 89, 37, 406)
	})
	for _, tc := range []struct {
		name             string
		ordinary, shared [4]int
	}{
		{"SharedSelectClose", [4]int{7, 10, 4, 4}, [4]int{23, 38, 16, 56}},
		{"SharedCASClose", [4]int{30, 44, 17, 40}, [4]int{55, 89, 37, 406}},
		{"SharedLengthClose", [4]int{25, 35, 13, 23}, [4]int{62, 102, 43, 827}},
		{"SharedDefaultClose", [4]int{25, 35, 13, 17}, [4]int{70, 117, 50, 1556}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fn := pkg.Func(tc.name)
			x, y := tc.ordinary, tc.shared
			checkFixedGraph(t, dir, fn, x[0], x[1], x[2], x[3])
			checkSharedLoop(t, dir, fn, y[0], y[1], y[2], y[3])
		})
	}
}

package schedtest

import "testing"

func TestFixedClock(t *testing.T) {
	const dir = "internal/ssac/testdata/clock"
	pkg := loadTestPackage(t, dir)
	checkFixedGraph(t, dir, pkg.Func("Sleepers"), 67, 86, 27, 32)
	checkFixedGraph(t, dir, pkg.Func("Saturate"), 6, 6, 1, 1)
	// Two sleeps started at different times can have the same deadline.
	// Only the interpreter retains their original durations until wake.
	checkFixedGraphMerges(t, dir, pkg.Func("Variable"), 64, 104, 44, 124, 6)
	checkSharedGraphMerges(t, dir, pkg.Func("Variable"), 166, 288, 129, 3506, 10)
	setTestOverlay(t, map[string]string{})
	runGoTests(t, dir, "TestClock", "TestClockHistory")
}

func TestCompiledClockValues(t *testing.T) {
	const dir = "internal/ssac/testdata/clock"
	pkg := loadTestPackage(t, dir)
	t.Run("elapsed", func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func("Elapsed"), 28, 36, 12, 14) })
	t.Run("extremes", func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func("Extremes"), 2, 2, 1, 1) })
	setTestOverlay(t, map[string]string{})
	runGoTests(t, dir, "TestArithmetic")
}

func TestCompiledCapturedClock(t *testing.T) {
	const dir = "internal/ssac/testdata/clock"
	fn := loadTestPackage(t, dir).Func("Stamp")
	checkFixedGraph(t, dir, fn, 12, 18, 7, 10)
	checkSharedLoop(t, dir, fn, 32, 52, 21, 126)
}

func TestCompiledAfter(t *testing.T) {
	const dir = "internal/ssac/testdata/clock"
	pkg := loadTestPackage(t, dir)
	for _, name := range []string{"Escapes", "DroppedLoop"} {
		if _, err := compileFixedSetup(pkg.Func(name)); err == nil {
			t.Fatal(name, "accepted an untracked timer")
		}
	}
	fn := pkg.Func("After")
	checkFixedGraph(t, dir, fn, 61, 101, 43, 92)
	checkSharedLoop(t, dir, fn, 148, 257, 115, 1218)
	checkFixedGraph(t, dir, pkg.Func("RepeatedAfter"), 6, 6, 1, 1)
}

func TestCompiledPendingTimers(t *testing.T) {
	const dir = "internal/ssac/testdata/clock"
	pkg := loadTestPackage(t, dir)
	t.Run("pending", func(t *testing.T) {
		checkFixedGraph(t, dir, pkg.Func("Pending"), 68, 110, 45, 139)
		checkSharedLoop(t, dir, pkg.Func("Pending"), 151, 256, 111, 1937)
	})
	t.Run("dropped", func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func("Dropped"), 32, 58, 28, 50) })
	t.Run("delayed", func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func("DelayedReceive"), 6, 7, 2, 2) })
	setTestOverlay(t, map[string]string{})
	runGoTests(t, dir, "TestOneShot")
}

func TestCompiledTimerControl(t *testing.T) {
	const dir = "internal/ssac/testdata/clock"
	pkg := loadTestPackage(t, dir)
	fn := pkg.Func("Controlled")
	checkFixedGraph(t, dir, fn, 48, 70, 24, 39)
	checkSharedLoop(t, dir, fn, 125, 209, 88, 1992)
	checkFixedGraph(t, dir, pkg.Func("QuietReset"), 15, 18, 6, 6)
	checkSharedLoop(t, dir, pkg.Func("QuietReset"), 17, 21, 7, 9)
	checkFixedGraph(t, dir, pkg.Func("ReadThenReset"), 21, 28, 10, 11)
	checkSharedLoop(t, dir, pkg.Func("ReadThenReset"), 59, 101, 45, 252)
	for _, name := range []string{"Rebound", "Overlap"} {
		if _, err := compileFixedSetup(pkg.Func(name)); err == nil {
			t.Fatal(name, "accepted an untracked timer")
		}
	}
}

func TestCompiledTicker(t *testing.T) {
	const dir = "internal/ssac/testdata/clock"
	pkg := loadTestPackage(t, dir)
	fn := pkg.Func("Ticking")
	checkFixedGraph(t, dir, fn, 146, 210, 71, 142)
	checkSharedLoop(t, dir, fn, 414, 674, 274, 9942)
	checkFixedGraph(t, dir, pkg.Func("Longest"), 3, 3, 1, 1)
	for _, name := range []string{"InvalidTicker", "InvalidReset"} {
		if _, err := compileFixedSetup(pkg.Func(name)); err == nil {
			t.Fatal(name, "accepted nonpositive interval")
		}
	}
}

package schedtest

import "testing"

func TestFixedClock(t *testing.T) {
	pkg := loadTestPackage(t, clockDir)
	checkFixedGraph(t, clockDir, pkg.Func("Sleepers"), 67, 86, 27, 32)
	checkFixedGraph(t, clockDir, pkg.Func("Saturate"), 6, 6, 1, 1)
	// Two sleeps started at different times can have the same deadline.
	// Only the interpreter retains their original durations until wake.
	checkFixedGraphMerges(t, clockDir, pkg.Func("Variable"), 64, 104, 44, 124, 6)
	checkSharedGraphMerges(t, clockDir, pkg.Func("Variable"), 166, 288, 129, 3506, 10)
	setTestOverlay(t, map[string]string{})
	runGoTests(t, clockDir, "TestClock", "TestClockHistory")
}

func TestCompiledClockValues(t *testing.T) {
	pkg := fixturePackage(clockDir)
	t.Run("elapsed", func(t *testing.T) { checkFixedGraph(t, clockDir, pkg(t).Func("Elapsed"), 28, 36, 12, 14) })
	t.Run("extremes", func(t *testing.T) { checkFixedGraph(t, clockDir, pkg(t).Func("Extremes"), 2, 2, 1, 1) })
	setTestOverlay(t, map[string]string{})
	runGoTests(t, clockDir, "TestArithmetic")
}

func TestCompiledCapturedClock(t *testing.T) {
	fn := loadTestPackage(t, clockDir).Func("Stamp")
	checkFixedGraph(t, clockDir, fn, 12, 18, 7, 10)
	checkSharedLoop(t, clockDir, fn, 32, 52, 21, 126)
}

func TestCompiledAfter(t *testing.T) {
	pkg := loadTestPackage(t, clockDir)
	for _, name := range []string{"Escapes", "DroppedLoop"} {
		if _, err := compileFixedSetup(pkg.Func(name)); err == nil {
			t.Fatal(name, "accepted an untracked timer")
		}
	}
	fn := pkg.Func("After")
	checkFixedGraph(t, clockDir, fn, 61, 101, 43, 92)
	checkSharedLoop(t, clockDir, fn, 148, 257, 115, 1218)
	checkFixedGraph(t, clockDir, pkg.Func("RepeatedAfter"), 6, 6, 1, 1)
}

func TestCompiledPendingTimers(t *testing.T) {
	pkg := fixturePackage(clockDir)
	t.Run("pending", func(t *testing.T) {
		checkFixedGraph(t, clockDir, pkg(t).Func("Pending"), 68, 110, 45, 139)
		checkSharedLoop(t, clockDir, pkg(t).Func("Pending"), 151, 256, 111, 1937)
	})
	t.Run("dropped", func(t *testing.T) { checkFixedGraph(t, clockDir, pkg(t).Func("Dropped"), 32, 58, 28, 50) })
	t.Run("delayed", func(t *testing.T) { checkFixedGraph(t, clockDir, pkg(t).Func("DelayedReceive"), 6, 7, 2, 2) })
	setTestOverlay(t, map[string]string{})
	runGoTests(t, clockDir, "TestOneShot")
}

func TestCompiledTimerControl(t *testing.T) {
	pkg := loadTestPackage(t, clockDir)
	fn := pkg.Func("Controlled")
	checkFixedGraph(t, clockDir, fn, 48, 70, 24, 39)
	checkSharedLoop(t, clockDir, fn, 125, 209, 88, 1992)
	checkFixedGraph(t, clockDir, pkg.Func("QuietReset"), 15, 18, 6, 6)
	checkSharedLoop(t, clockDir, pkg.Func("QuietReset"), 17, 21, 7, 9)
	checkFixedGraph(t, clockDir, pkg.Func("ReadThenReset"), 21, 28, 10, 11)
	checkSharedLoop(t, clockDir, pkg.Func("ReadThenReset"), 59, 101, 45, 252)
	for _, name := range []string{"Rebound", "Overlap"} {
		if _, err := compileFixedSetup(pkg.Func(name)); err == nil {
			t.Fatal(name, "accepted an untracked timer")
		}
	}
}

func TestCompiledTicker(t *testing.T) {
	pkg := loadTestPackage(t, clockDir)
	fn := pkg.Func("Ticking")
	checkFixedGraph(t, clockDir, fn, 146, 210, 71, 142)
	checkSharedLoop(t, clockDir, fn, 414, 674, 274, 9942)
	checkFixedGraph(t, clockDir, pkg.Func("Longest"), 3, 3, 1, 1)
	for _, name := range []string{"InvalidTicker", "InvalidReset"} {
		if _, err := compileFixedSetup(pkg.Func(name)); err == nil {
			t.Fatal(name, "accepted nonpositive interval")
		}
	}
}

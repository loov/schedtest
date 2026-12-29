//go:build crosscheck && !schedtest_ssa

package schedtest

func init() {
	crossVariant = func() TestVariant { return TestVariant{TestCrosscheckLinearOverlay, crossConfig()} }
}

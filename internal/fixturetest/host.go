//go:build !schedtest_ssa

package fixturetest

import (
	st "github.com/loov/schedtest"
	"github.com/loov/schedtest/internal/ssac"
	"golang.org/x/tools/go/ssa"
)

// Main builds all named fixtures along with the ordinary package tests.
func Main(frames ...FrameSpec) {
	if len(frames) != 0 {
		ssac.FrameHelper = frameHelpers(frames)
	}
	ssac.FixturePrefix = fixturePrefix
	ssac.Inspect = inspect
	st.CompiledTestMain(nil)
}

func inspect(fn *ssa.Function, shared bool, prefix string, rejected error) ssac.Source {
	if fn.Parent() != nil || fn.Signature.Recv() != nil || len(fn.Params) != 1 || prefix == "" && rejected == nil {
		return nil
	}
	var src ssac.Source
	src.Line("package %s", fn.Pkg.Pkg.Name())
	src.Line("import @fixture %q", "github.com/loov/schedtest/internal/fixturetest")
	if rejected != nil {
		src.Line("func init(){ @fixture.Rejected(%s,%t,%q) }", fn.Name(), shared, rejected.Error())
	} else {
		src.Line("func init(){ @fixture.Register(%s,%t,%smachineSSA) }", fn.Name(), shared, prefix)
	}
	return src
}

func fixturePrefix(fn *ssa.Function, shared bool) string {
	if fn.Parent() != nil || fn.Signature.Recv() != nil {
		return ""
	}
	if shared {
		return "shared_" + fn.Name() + "_"
	}
	return "fixed_" + fn.Name() + "_"
}

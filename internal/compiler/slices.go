package compiler

import (
	"go/constant"
	"go/types"
	"math"

	"golang.org/x/tools/go/ssa"
)

func builtin(c *ssa.Call) string {
	if fn, ok := c.Call.Value.(*ssa.Builtin); ok {
		return fn.Name()
	}
	return ""
}

// Generic instantiation can leave an integral float or complex
// constant behind an integer SSA type. Int64Val requires an Int.
func integerValue(c *ssa.Const) (int64, bool) {
	t, ok := c.Type().Underlying().(*types.Basic)
	if !ok || t.Info()&types.IsInteger == 0 || c.Value == nil {
		return 0, false
	}
	return constant.Int64Val(constant.ToInt(c.Value))
}

func staticIndex(v ssa.Value) (int, bool) {
	c, ok := v.(*ssa.Const)
	if !ok {
		return 0, false
	}
	n, ok := integerValue(c)
	return int(n), ok && n >= 0 && n <= math.MaxInt
}

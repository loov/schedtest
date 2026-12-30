package compiler

import (
	"go/types"
)

func isOnce(t types.Type) bool { return syncType(t, "Once") }

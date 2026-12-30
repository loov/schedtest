// Package runtime provides storage for suspended model execution.
package runtime

import (
	gobuild "go/build"
	"math"
	"math/bits"
	"runtime"
	"slices"
)

// Limitation is a panic value for an operation the model cannot represent.
type Limitation string

// Match runtime.maxAlloc (internal/runtime/sys.MaxAlloc in Go 1.28).
// This is an allocation limit, not a bound on unsafe.Slice views.
var maxAllocationBytes = func() int64 {
	switch {
	case runtime.GOARCH == "mips" || runtime.GOARCH == "mipsle":
		return 1<<31 - 1
	case bits.UintSize == 32:
		return 1<<32 - 1
	case runtime.GOARCH == "wasm":
		return 1 << 32
	case runtime.GOOS == "ios" && runtime.GOARCH == "arm64":
		return 1 << 40
	case runtime.GOOS == "openbsd" && runtime.GOARCH == "arm64" && slices.Contains(gobuild.Default.ReleaseTags, "go1.28"):
		return 1 << 39
	default:
		return 1 << 48
	}
}()

// MaxElements is the largest legal element count for a Go
// allocation with the given element size and header, in bytes.
func MaxElements(size, header int64) int64 {
	if size == 0 {
		return math.MaxInt
	}
	return min(int64(math.MaxInt), (maxAllocationBytes-header)/size)
}

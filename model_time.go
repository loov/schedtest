package schedtest

import "github.com/loov/schedtest/internal/modelruntime"

func modelNow(now int64) modelruntime.Instant {
	return modelruntime.Instant{Ticks: uint64(timeAt(now)), Clock: true}
}

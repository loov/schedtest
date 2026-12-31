package schedtest

import "github.com/loov/schedtest/internal/runtime"

type modelTime = runtime.Instant

func modelNow(now int64) modelTime { return modelTime{Ticks: uint64(timeAt(now)), Clock: true} }

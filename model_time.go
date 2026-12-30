package schedtest

import modelruntime "github.com/loov/schedtest/internal/runtime"

type modelTime = modelruntime.Instant

func modelNow(now int64) modelTime { return modelTime{Ticks: uint64(timeAt(now)), Clock: true} }

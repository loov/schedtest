package schedtest

import "math"

// A typed snapshot stores the instant itself. Managed frames use
// interned IDs for the largest clock values. Comparing those IDs would
// depend on which actor happened to evaluate Add first.
type modelTime struct {
	ticks uint64
	clock bool // distinguish the logical clock from times near Go's zero
}

func modelNow(now int64) modelTime { return modelTime{uint64(timeAt(now)), true} }

func (t modelTime) IsZero() bool           { return t == modelTime{} }
func (t modelTime) Equal(u modelTime) bool { return t == u }
func (t modelTime) Before(u modelTime) bool {
	if t.clock != u.clock {
		return u.clock
	}
	if t.clock {
		return t.ticks < u.ticks
	}
	return int64(t.ticks) < int64(u.ticks)
}
func (t modelTime) After(u modelTime) bool { return u.Before(t) }
func (t modelTime) Compare(u modelTime) int {
	if t == u {
		return 0
	}
	if t.Before(u) {
		return -1
	}
	return 1
}

func (t modelTime) Sub(u modelTime) int64 {
	if t == u {
		return 0
	}
	if t.Before(u) {
		d := u.ticks - t.ticks
		if t.clock != u.clock || d > math.MaxInt64 {
			return math.MinInt64
		}
		return -int64(d)
	}
	d := t.ticks - u.ticks
	if t.clock != u.clock || d > math.MaxInt64 {
		return math.MaxInt64
	}
	return int64(d)
}

// Match the two disjoint ranges accepted by program.addTime. An
// addition outside these ranges is a model limit, not a Go panic.
func (t modelTime) Add(d int64) (modelTime, bool) {
	sum := t.ticks + uint64(d)
	if t.clock {
		return modelTime{sum, true}, sum >= timeSplit && (sum < t.ticks) == (d < 0)
	}
	return modelTime{sum, false}, int64(sum) < timeSplit && (int64(sum) < int64(t.ticks)) == (d < 0)
}

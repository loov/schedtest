package schedtest

import "math"

// A typed snapshot stores the instant itself. The interpreter uses
// interned IDs for the largest clock values. Comparing those IDs would
// depend on which actor happened to evaluate Add first.
type ssaTime struct {
	ticks uint64
	clock bool // distinguish the logical clock from times near Go's zero
}

func ssaNow(now int64) ssaTime { return ssaTime{uint64(timeAt(now)), true} }

func (t ssaTime) IsZero() bool         { return t == ssaTime{} }
func (t ssaTime) Equal(u ssaTime) bool { return t == u }
func (t ssaTime) Before(u ssaTime) bool {
	if t.clock != u.clock {
		return u.clock
	}
	if t.clock {
		return t.ticks < u.ticks
	}
	return int64(t.ticks) < int64(u.ticks)
}
func (t ssaTime) After(u ssaTime) bool { return u.Before(t) }
func (t ssaTime) Compare(u ssaTime) int {
	if t == u {
		return 0
	}
	if t.Before(u) {
		return -1
	}
	return 1
}

func (t ssaTime) Sub(u ssaTime) int64 {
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
func (t ssaTime) Add(d int64) (ssaTime, bool) {
	sum := t.ticks + uint64(d)
	if t.clock {
		return ssaTime{sum, true}, sum >= timeSplit && (sum < t.ticks) == (d < 0)
	}
	return ssaTime{sum, false}, int64(sum) < timeSplit && (int64(sum) < int64(t.ticks)) == (d < 0)
}

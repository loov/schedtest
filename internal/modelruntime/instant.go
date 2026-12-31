package modelruntime

// InstantSplit separates the two ranges used by the logical clock.
const InstantSplit = 1<<58 - 1

// A typed snapshot stores the instant itself. Managed frames use
// interned IDs for the largest clock values. Comparing those IDs would
// depend on which actor happened to evaluate Add first.
type Instant struct {
	Ticks uint64
	Clock bool // distinguish the logical clock from times near Go's zero
}

func (t Instant) IsZero() bool         { return t == Instant{} }
func (t Instant) Equal(u Instant) bool { return t == u }
func (t Instant) Before(u Instant) bool {
	if t.Clock != u.Clock {
		return u.Clock
	}
	if t.Clock {
		return t.Ticks < u.Ticks
	}
	return int64(t.Ticks) < int64(u.Ticks)
}
func (t Instant) After(u Instant) bool { return u.Before(t) }
func (t Instant) Compare(u Instant) int {
	if t == u {
		return 0
	}
	if t.Before(u) {
		return -1
	}
	return 1
}

func (t Instant) Sub(u Instant) int64 {
	if t == u {
		return 0
	}
	if t.Before(u) {
		d := u.Ticks - t.Ticks
		if t.Clock != u.Clock || d > 1<<63-1 {
			return -1 << 63
		}
		return -int64(d)
	}
	d := t.Ticks - u.Ticks
	if t.Clock != u.Clock || d > 1<<63-1 {
		return 1<<63 - 1
	}
	return int64(d)
}

// Add reports whether the sum stayed in the original range of times.
// Crossing the gap between the two ranges exceeds the model limit.
func (t Instant) Add(d int64) (Instant, bool) {
	sum := t.Ticks + uint64(d)
	if t.Clock {
		return Instant{sum, true}, sum >= InstantSplit && (sum < t.Ticks) == (d < 0)
	}
	return Instant{sum, false}, int64(sum) < InstantSplit && (int64(sum) < int64(t.Ticks)) == (d < 0)
}

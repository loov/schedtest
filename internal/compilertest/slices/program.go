// Package slices exercises typed snapshots with a runtime choice of backing array.
package slices

import "github.com/loov/schedtest"

// Grow retains a pointer across append. Each actor chooses whether to
// share the appended element with other actors or use private storage.
func Grow(s *schedtest.Scenario) {
	var cells [3]int
	s.Group("writer", 2, func(a *schedtest.Actor) {
		spare := a.Choose("capacity", 2)
		window := cells[1 : 2 : 2+spare]
		p := &window[0]
		a.Step("grow")
		buf := append(window, *p+1)
		a.Step("write")
		buf[0] += buf[1]
		*p += buf[0]
		cells[0] += len(buf)
	})
	s.Invariant(func() bool { return cells[0] <= 4 })
}

// Overlap allocates after a yield. A second append moves the slice
// while an older view and a pointer into it remain live.
func Overlap(s *schedtest.Scenario) {
	var out [8]int
	var done bool
	s.Go("owner", func(a *schedtest.Actor) {
		n := a.Choose("length", 2) + 1
		data := make([]int, n, 3)
		data[0] = 7
		a.Step("fill")
		more := append(data, 9)
		p := &more[1]
		tail := more[1:]
		next := append(more, more...)
		a.Step("read")
		*p = 4
		out[0] = tail[0]
		out[1] = next[1]
		out[2] = len(next)
		out[3] = cap(next)
		out[4] = len(tail)
		out[5] = cap(tail)
		copy(out[1:5], out[:4])
		out[6] = *p
		out[7] = next[len(next)-1]
		done = true
	})
	s.Invariant(func() bool {
		if !done {
			return true
		}
		short := out[2] == 9 && out[3] == 4
		long := out[2] == 0 && out[3] == 6
		return (short || long) && out[0] == 4 && out[1] == 4 &&
			out[4] == 6 && out[5] == 2 && out[6] == 4 && out[7] == 9
	})
}

// Direct keeps an array element address live without an intervening slice.
func Direct(s *schedtest.Scenario) {
	var data [3]int
	s.Go("user", func(a *schedtest.Actor) {
		i := a.Choose("element", 2)
		p := &data[1+i]
		a.Step("update")
		*p = 5
		data[0] = *p
	})
}

func Unbounded(s *schedtest.Scenario) {
	s.Go("user", func(a *schedtest.Actor) {
		n := a.Choose("length", 2)
		buf := make([]int, n)
		a.Step("read")
		_ = buf[:]
	})
}

// Offset keeps an address beyond byte range in a slice whose own
// length and capacity fit in one byte.
func Offset(s *schedtest.Scenario) {
	var data [257]int
	s.Go("user", func(a *schedtest.Actor) {
		tail := data[250:251]
		a.Step("extend")
		p := &tail[:cap(tail)][6]
		a.Step("write")
		*p = 17
		data[0] = cap(tail)
	})
}

// Capture shares setup views between the actor group and the invariant.
// The slice headers stay constant while their elements change.
func Capture(s *schedtest.Scenario) {
	var data [4]int
	p := &data[1]
	view := data[1:2:4]
	buf := make([]int, 2)
	s.Group("worker", 2, func(a *schedtest.Actor) {
		n := a.Choose("capacity", 2)
		before := view[: 1 : 1+n]
		a.Step("add")
		after := append(before, *p+1)
		buf[n]++
		a.Step("observe")
		*p += after[1]
		data[0] += buf[n]
	})
	s.Invariant(func() bool { return buf[0]+buf[1] <= 2 })
}

// Observe uses the setup view only in the invariant. Its offset is
// larger than the largest address needed by the actors.
func Observe(s *schedtest.Scenario) {
	var data [257]int
	tail := data[256:]
	p := &tail[0]
	s.Group("writer", 2, func(*schedtest.Actor) { data[256]++ })
	s.Invariant(func() bool { return *p+tail[0] <= 4 })
}

func Reassign(s *schedtest.Scenario) {
	buf := make([]int, 0, 2)
	s.Go("writer", func(*schedtest.Actor) { buf = append(buf, 1) })
}

func Reinitialize(s *schedtest.Scenario) {
	var data [3]int
	p := &data[0]
	s.Go("writer", func(*schedtest.Actor) { *p = 4 })
	p = &data[1]
}

// Identity reaches the same step with all backing elements zero.
// The only difference between the two frames is which array q addresses.
func Identity(s *schedtest.Scenario) {
	var same bool
	var value int
	var done bool
	s.Go("owner", func(a *schedtest.Actor) {
		data := make([]int, 1, 2)
		n := a.Choose("capacity", 2)
		other := append(data[:1:1+n], 0)
		p, q := &data[0], &other[0]
		a.Step("compare")
		same = p == q
		*p = 7
		value = *q
		done = true
	})
	s.Invariant(func() bool { return !done || same == (value == 7) })
}

// Rebind retains a pointer across another writer's replacement of both
// captured variables. Left and right have different lengths and offsets.
func Rebind(s *schedtest.Scenario) {
	var left [2]int
	var right [4]int
	view := left[:1]
	p := &left[0]
	s.Group("writer", 2, func(a *schedtest.Actor) {
		old := &view[0]
		n := a.Choose("offset", 2)
		view = right[n+1 : n+2 : n+3]
		p = &view[0]
		a.Step("write")
		*old++
		*p += 2
		view[0] += 4
	})
	s.Invariant(func() bool { return *p+view[0] <= 28 })
}

func ClearView(s *schedtest.Scenario) {
	view := make([]int, 1)
	s.Go("owner", func(*schedtest.Actor) { view = nil })
	s.Invariant(func() bool { return len(view) <= 1 })
}

// Publish grows the shared buffer twice. The first element pointer
// remains live in another actor after the second growth.
func Publish(s *schedtest.Scenario) {
	buf := make([]int, 1)
	var sum int
	s.Group("writer", 2, func(a *schedtest.Actor) {
		n := a.Choose("delta", 2) + 1
		buf = append(buf, n)
		p := &buf[0]
		a.Step("update")
		*p += n
		sum += buf[0]
	})
	s.Invariant(func() bool { return len(buf)+cap(buf) <= 7 })
}

// Replace publishes both a slice and a pointer into it after a step.
func Replace(s *schedtest.Scenario) {
	view := make([]int, 1)
	p := &view[0]
	s.Group("writer", 2, func(a *schedtest.Actor) {
		n := a.Choose("value", 2) + 1
		fresh := make([]int, n, 3)
		fresh[0] = n
		a.Step("publish")
		view = fresh
		p = &fresh[0]
		a.Step("read")
		*p += fresh[0]
	})
	s.Invariant(func() bool { return view[0]+*p <= 16 })
}

// TooLarge would need more than the maximum number of published elements.
func TooLarge(s *schedtest.Scenario) {
	buf := make([]int, 1)
	s.Group("owner", 2, func(*schedtest.Actor) { buf = make([]int, 40000) })
	s.Invariant(func() bool { return len(buf) > 0 })
}

// Boundary keeps a one-past-end view while the next actor can allocate
// at the same site. The array itself is also live past the step.
func Boundary(s *schedtest.Scenario) {
	var base [1]int
	shared := base[:]
	var count int
	s.Group("writer", 2, func(a *schedtest.Actor) {
		var data [2]int
		data[1] = 4
		tail := data[2:]
		shared = data[:]
		a.Step("read")
		count += data[1] + cap(tail)
		shared[0]++
	})
	s.Invariant(func() bool { return count <= 8 })
}

// Chain sends a reslice through two mutable descriptors. Saving the
// append result must preserve the offset of every surviving alias.
func Chain(s *schedtest.Scenario) {
	var base [2]int
	view := base[:1:1]
	other := view
	var result int
	s.Go("writer", func(a *schedtest.Actor) {
		buf := append(view, 3)
		view = buf
		other = view[1:]
		p := &other[0]
		a.Step("again")
		buf = append(view, 7)
		view = buf
		a.Step("observe")
		*p += 1
		result = 100*other[0] + 10*view[1] + buf[2]
	})
	s.Invariant(func() bool { return result+len(view)+len(other) <= 441 })
}

// IndexCases checks the bounds of a view with a nonzero offset. The
// backing has room for a third element, but the view has length two.
func IndexCases(s *schedtest.Scenario) {
	var data [4]int
	s.Go("index", func(a *schedtest.Actor) {
		view := data[1:3]
		i := a.Choose("which", 5) - 1
		if i == 3 {
			_ = view[^uint64(i-3)]
			return
		}
		p := &view[i]
		a.Step("update")
		*p = 9
		if data[i+1] != 9 {
			panic("wrong address")
		}
	})
}

// SetupLoop permutes the same two narrow values on the loop edge.
// Addition wraps before the branch selects the registration.
func SetupLoop(s *schedtest.Scenario) {
	var data [3]uint8
	x, y := uint8(255), uint8(1)
	for i := range data {
		data[i] = x
		x, y = y, x
	}
	if data[0]+data[1] == 0 {
		s.Go("check", func(*schedtest.Actor) {
			if data[0] != 255 || data[1] != 1 || data[2] != 255 {
				panic("wrong setup")
			}
		})
	}
}

// AppendPair suspends while evaluating the second element. The first
// value and the original slice length must both survive the choice.
func AppendPair(s *schedtest.Scenario) {
	buf := make([]int, 0, 2)
	s.Go("pair", func(a *schedtest.Actor) {
		first := a.Choose("first", 2)
		buf = append(buf, first, a.Choose("second", 2))
	})
	s.Invariant(func() bool {
		return len(buf) == 0 || len(buf) == 2 && buf[0]+buf[1] <= 2
	})
}

// A shifted view must retain its low offset even if every dynamic
// index is a multiple of 128. A second write goes through a helper.
func SparseAlias(s *schedtest.Scenario) {
	var data [257]int
	window := data[1:]
	data[0] = 7
	s.Go("update", func(a *schedtest.Actor) {
		i := a.Choose("slot", 2)
		p := &window[i*128]
		a.Step("apply")
		*p = 11
		writeBucket(&data[256])
		if data[0] != 7 || data[256] != 13 || *p != 11 {
			panic("aliased buckets")
		}
	})
}

func writeBucket[T ~int](p *T) { *p = 13 }

// Both coordinates are needed when the element is written after a
// pause. The copied row must also survive an overwrite of the source.
func MatrixCopy(s *schedtest.Scenario) {
	var values [2][2]int
	s.Go("copy", func(a *schedtest.Actor) {
		row := a.Choose("row", 2)
		p := &values[row][1-row]
		a.Step("set")
		*p = 11
		copy := values[row]
		*p = 3
		a.Step("move")
		values[1-row] = copy
		if values[1-row][1-row] != 11 || values[row][1-row] != 3 {
			panic("lost row")
		}
	})
}

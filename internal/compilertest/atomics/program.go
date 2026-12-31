package atomics

import (
	"sync"
	"sync/atomic"

	"github.com/loov/schedtest"
)

type number = atomic.Int32

type counters struct {
	total number
	flag  atomic.Bool
}

func update[T ~int32](n *number, delta T) int32 {
	return n.Add(int32(delta))
}

// Both actors can load the same old value. The loser of the CAS
// observes the winner's update and must leave the count unchanged.
func Compete(s *schedtest.Scenario) {
	var c counters
	c.total.Store(10)
	s.Group("try", 2, func(*schedtest.Actor) {
		old := c.total.Load()
		if c.total.CompareAndSwap(old, old+1) {
			c.flag.Store(true)
		}
	})
	s.Invariant(func() bool { return !c.flag.Load() || c.total.Load() >= 11 })
}

func Words(s *schedtest.Scenario) {
	var c counters
	var bits atomic.Uint64
	var raw uint32
	c.total.Store(2147483647)
	s.Go("update", func(*schedtest.Actor) {
		if update(&c.total, int32(1)) != -2147483648 || c.total.Swap(2) != -2147483648 {
			panic("wrap")
		}
		if bits.Or(1<<63) != 0 || bits.And(0) != 1<<63 {
			panic("bits")
		}
		if c.flag.Swap(true) || !c.flag.CompareAndSwap(true, false) {
			panic("bool")
		}
		atomic.StoreUint32(&raw, 1)
		if atomic.OrUint32(&raw, 4) != 1 || atomic.AndUint32(&raw, 4) != 5 || atomic.SwapUint32(&raw, 7) != 4 {
			panic("functions")
		}
		if !atomic.CompareAndSwapUint32(&raw, 7, 0) || atomic.AddUint32(&raw, 3) != 3 || atomic.LoadUint32(&raw) != 3 {
			panic("result")
		}
	})
}

// Evaluate Store's argument once before the gate. The change can
// happen before the load, while Store is parked, or after it returns.
func Argument(s *schedtest.Scenario) {
	var src int64
	var dst atomic.Int64
	atomic.StoreInt64(&src, 1)
	dst.Store(atomic.LoadInt64(&src))
	s.Go("copy", func(*schedtest.Actor) { dst.Store(src + 2) })
	s.Go("change", func(*schedtest.Actor) { src = 2 })
	s.Invariant(func() bool { return dst.Load() != 2 })
}

func Repeated(s *schedtest.Scenario) {
	var u atomic.Uint64
	var v atomic.Uint32
	s.Go("repeat", func(*schedtest.Actor) {
		add := func() { u.Add(1) }
		for i := range 2 {
			add()
			v.Store(uint32(i))
		}
		if u.Load() != 2 || v.Load() != 1 {
			panic("loop")
		}
	})
}

func Pointer(s *schedtest.Scenario) {
	var x atomic.Pointer[int]
	s.Go("pointer", func(*schedtest.Actor) { x.Store(nil) })
}

func Box(s *schedtest.Scenario) {
	var x atomic.Value
	s.Go("box", func(*schedtest.Actor) { x.Store(1) })
}

func WriteCheck(s *schedtest.Scenario) {
	var x atomic.Int64
	s.Go("write", func(*schedtest.Actor) { x.Store(1) })
	s.Invariant(func() bool { return x.Add(1) > 0 })
}

func Unknown(s *schedtest.Scenario) {
	var a, b atomic.Int32
	s.Go("select", func(actor *schedtest.Actor) {
		p := &a
		if actor.Choose("pick", 2) == 1 {
			p = &b
		}
		p.Store(3)
	})
}

func Address(s *schedtest.Scenario) {
	var x atomic.Uintptr
	s.Go("address", func(*schedtest.Actor) { x.Add(1) })
}

func finish(mu *sync.Mutex, n *atomic.Int32) {
	mu.Lock()
	defer mu.Unlock()
	defer n.Store(n.Load() + 1)
	n.Store(9)
}

// The inner store runs under the lock and restores its saved argument.
// The outer store waits until after the helper returns.
func Deferred(s *schedtest.Scenario) {
	var mu sync.Mutex
	var n atomic.Int32
	var done uint32
	s.Go("change", func(*schedtest.Actor) {
		defer atomic.StoreUint32(&done, 1)
		finish(&mu, &n)
		if n.Load() != 1 {
			panic("defer operand")
		}
	})
	s.Go("observe", func(*schedtest.Actor) {
		mu.Lock()
		defer mu.Unlock()
		if n.Load() == 9 {
			panic("early unlock")
		}
	})
	s.Invariant(func() bool { return atomic.LoadUint32(&done) == 0 || n.Load() == 1 })
}

func ConditionalDefer(s *schedtest.Scenario) {
	var n atomic.Int32
	s.Go("write", func(a *schedtest.Actor) {
		if a.Choose("pick", 2) == 1 {
			defer n.Store(1)
		}
		a.Step("wait")
	})
}

func LoopDefer(s *schedtest.Scenario) {
	var n atomic.Int32
	s.Go("write", func(*schedtest.Actor) {
		for i := range 2 {
			defer n.Store(int32(i))
		}
	})
}

func Panic(s *schedtest.Scenario) {
	var x atomic.Int64
	s.Go("actor", func(a *schedtest.Actor) {
		n := a.Choose("n", 3)
		defer x.Store(int64(n))
		defer x.Store(4)
		panic(n)
	})
}

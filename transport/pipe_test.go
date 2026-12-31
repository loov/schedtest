package transport

import (
	"errors"
	"io"
	"net"
	"os"
	"testing"
	"testing/synctest"
	"time"

	"github.com/loov/schedtest"
)

// A deadline update wakes both directions, but an idle pipe has no
// waiters to notify.
func TestIdleDeadlineAllocs(t *testing.T) {
	a, _ := Pipe(1)
	if allocs := testing.AllocsPerRun(100, func() {
		if err := a.SetDeadline(time.Time{}); err != nil {
			t.Fatal(err)
		}
	}); allocs != 0 {
		t.Fatalf("idle deadline change allocated %v times", allocs)
	}
}

// Refill a drained pipe after a partial read. The new contents must
// replace the entire previous message without growing a new buffer.
func TestBufferedRefill(t *testing.T) {
	a, b := Pipe(4096)
	var data [3]byte
	if _, err := a.Write([]byte("abc")); err != nil {
		t.Fatal(err)
	}
	for _, dst := range [][]byte{data[:1], data[1:]} {
		if n, err := b.Read(dst); n != len(dst) || err != nil {
			t.Fatal(n, err)
		}
	}
	if string(data[:]) != "abc" {
		t.Fatal(data)
	}
	msg := make([]byte, 4096)
	var out [4096]byte
	msg[0] = 1
	msg[4095] = 2
	if allocs := testing.AllocsPerRun(100, func() {
		if n, err := a.Write(msg); n != len(msg) || err != nil {
			t.Fatal(n, err)
		}
		if n, err := b.Read(out[:4095]); n != 4095 || err != nil || out[0] != 1 {
			t.Fatal(n, err)
		}
		if n, err := b.Read(out[4095:]); n != 1 || err != nil || out[4095] != 2 {
			t.Fatal(n, err)
		}
	}); allocs != 0 {
		t.Fatalf("buffered round trip allocated %v times", allocs)
	}
}

func TestRendezvous(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		schedtest.Check(t, func(s *schedtest.Scenario) {
			a, b := Pipe(0)
			s.Go("writer", func(*schedtest.Actor) {
				n, e := a.Write([]byte{1, 2})
				if n != 1 || e != io.ErrClosedPipe {
					panic("partial write")
				}
			})
			s.Go("reader", func(*schedtest.Actor) {
				data := make([]byte, 1)
				if n, e := b.Read(data); n != 1 || e != nil || data[0] != 1 {
					panic("first byte")
				}
				b.CloseRead()
			})
		}, schedtest.Options{})
	})
}
func TestDeadline(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		schedtest.Check(t, func(s *schedtest.Scenario) {
			a, _ := Pipe(1)
			s.Go("write", func(*schedtest.Actor) {
				n, e := a.Write([]byte{1, 2})
				if n > 1 || e != os.ErrDeadlineExceeded {
					panic("deadline")
				}
			})
			s.Go("deadline", func(*schedtest.Actor) { a.SetWriteDeadline(time.Now().Add(time.Millisecond)) })
		}, schedtest.Options{})
	})
}
func TestDuplex(t *testing.T) {
	a, b := Pipe(4)
	a.FailWrite(2, io.ErrUnexpectedEOF)
	bufs := net.Buffers{[]byte("a"), []byte("bc")}
	if n, e := a.WriteBuffers(&bufs); n != 2 || e != io.ErrUnexpectedEOF || len(bufs) != 1 || string(bufs[0]) != "c" {
		t.Fatal(n, e, bufs)
	}
	a.CloseWrite()
	data, e := io.ReadAll(b)
	if e != nil || string(data) != "ab" {
		t.Fatal(data, e)
	}
	if n, e := b.Write([]byte("d")); n != 1 || e != nil {
		t.Fatal(n, e)
	}
	b.Close()
	data, e = io.ReadAll(a)
	if e != nil || string(data) != "d" {
		t.Fatal(data, e)
	}
}

func TestInterruptRendezvous(t *testing.T) {
	schedtest.Run(t, testInterruptRendezvous)
}

func testInterruptRendezvous(t *testing.T) {
	schedtest.Check(t, func(s *schedtest.Scenario) {
		writer, reader := Pipe(0)
		s.Go("writer", func(*schedtest.Actor) {
			n, err := writer.Write([]byte{1, 2, 3})
			if n != 2 || err != io.ErrShortWrite {
				panic("failed at wrong offset")
			}
			writer.CloseWrite()
		})
		s.Go("reader", func(*schedtest.Actor) {
			buf := make([]byte, 2)
			if n, _ := reader.Read(buf[:1]); n != 1 || buf[0] != 1 {
				panic("first read")
			}
			writer.FailWrite(1, io.ErrShortWrite)
			if n, _ := reader.Read(buf); n != 1 || buf[0] != 2 {
				panic("unexpected suffix")
			}
			if n, err := reader.Read(buf); n != 0 || err != io.EOF {
				panic("expected EOF")
			}
		})
	}, schedtest.Options{})
}

func TestReadDeadline(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		schedtest.Check(t, func(s *schedtest.Scenario) {
			_, b := Pipe(1)
			s.Go("read", func(*schedtest.Actor) {
				if n, e := b.Read(make([]byte, 1)); n != 0 || e != os.ErrDeadlineExceeded {
					panic("deadline")
				}
			})
			s.Go("deadline", func(*schedtest.Actor) { b.SetReadDeadline(time.Now().Add(time.Millisecond)) })
		}, schedtest.Options{})
	})
}

func TestDeadlineError(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, b := Pipe(0)
		b.SetReadDeadline(time.Now().Add(time.Second))
		_, e := b.Read(make([]byte, 1))
		var ne net.Error
		if !errors.Is(e, os.ErrDeadlineExceeded) || !errors.As(e, &ne) || !ne.Timeout() {
			t.Fatal(e)
		}
		a.SetWriteDeadline(time.Now().Add(-time.Second))
		if n, e := a.Write([]byte("x")); n != 0 || !errors.Is(e, os.ErrDeadlineExceeded) {
			t.Fatal(n, e)
		}
	})
}

func TestDeadlineChangeWhileBlocked(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, b := Pipe(1)
		b.SetReadDeadline(time.Now().Add(time.Second))
		done := make(chan error)
		go func() {
			_, e := b.Read(make([]byte, 1))
			done <- e
		}()
		synctest.Wait()
		b.SetReadDeadline(time.Time{})
		time.Sleep(2 * time.Second)
		synctest.Wait()
		select {
		case e := <-done:
			t.Fatal("cleared deadline still fired:", e)
		default:
		}
		b.SetReadDeadline(time.Now().Add(time.Second))
		if e := <-done; e != os.ErrDeadlineExceeded {
			t.Fatal(e)
		}
		a.Close()
	})
}

func TestSelfClose(t *testing.T) {
	a, b := Pipe(1)
	a.Close()
	if _, e := a.Read(make([]byte, 1)); e != io.ErrClosedPipe {
		t.Fatal("read after close:", e)
	}
	if _, e := a.Write([]byte("x")); e != io.ErrClosedPipe {
		t.Fatal("write after close:", e)
	}
	if _, e := b.Read(make([]byte, 1)); e != io.EOF {
		t.Fatal("peer read:", e)
	}
	if _, e := b.Write([]byte("x")); e != io.ErrClosedPipe {
		t.Fatal("peer write:", e)
	}
}

func TestFailWrite(t *testing.T) {
	a, b := Pipe(4)
	a.FailWrite(1, io.ErrShortWrite)
	if n, e := a.Write([]byte("abc")); n != 1 || e != io.ErrShortWrite {
		t.Fatal(n, e)
	}
	if n, e := a.Write([]byte("d")); n != 0 || e != io.ErrShortWrite {
		t.Fatal("failure did not persist:", n, e)
	}
	a.FailWrite(0, nil)
	if n, e := a.Write([]byte("e")); n != 1 || e != nil {
		t.Fatal("nil did not clear:", n, e)
	}
	a.CloseWrite()
	if data, e := io.ReadAll(b); e != nil || string(data) != "ae" {
		t.Fatal(string(data), e)
	}
}

func TestAddr(t *testing.T) {
	a, _ := Pipe(0)
	var c net.Conn = a
	if c.LocalAddr().Network() != "pipe" || c.RemoteAddr().String() != "pipe" {
		t.Fatal(c.LocalAddr(), c.RemoteAddr())
	}
}

// TestHalfClosed covers what net.Pipe cannot do: bytes that outlive the
// peer's Close, one closed direction, and an injected write failure.
func TestHalfClosed(t *testing.T) {
	past := time.Now().Add(-time.Second)
	a, b := Pipe(2)
	a.Write([]byte("x"))
	a.Close()
	if e := b.SetReadDeadline(past); e != nil {
		t.Fatal("deadline with buffered bytes:", e)
	}
	if n, e := b.Read(make([]byte, 1)); n != 0 || e != os.ErrDeadlineExceeded {
		t.Fatal("expired read:", n, e)
	}
	if e := b.SetReadDeadline(time.Time{}); e != nil {
		t.Fatal(e)
	}
	if n, e := b.Read(nil); n != 0 || e != nil {
		t.Fatal("empty read before the last byte:", n, e)
	}
	if n, e := b.Read(make([]byte, 1)); n != 1 || e != nil {
		t.Fatal("buffered read:", n, e)
	}
	if n, e := b.Read(nil); n != 0 || e != io.EOF {
		t.Fatal("empty read after the last byte:", n, e)
	}
	if e := b.SetDeadline(past); e != io.ErrClosedPipe {
		t.Fatal("deadline after the last byte:", e)
	}

	a, _ = Pipe(2)
	a.CloseWrite()
	if e := a.SetDeadline(time.Time{}); e != nil {
		t.Fatal("deadline after CloseWrite:", e)
	}
	if n, e := a.Write(nil); n != 0 || e != io.ErrClosedPipe {
		t.Fatal("empty write after CloseWrite:", n, e)
	}

	a, _ = Pipe(2)
	a.FailWrite(0, io.ErrShortWrite)
	if n, e := a.Write(nil); n != 0 || e != io.ErrShortWrite {
		t.Fatal("empty write after FailWrite:", n, e)
	}
}

// TestCloseBothDirections requires the peer to see both directions close
// at once, and allows both endpoints to close at the same time.
func TestCloseBothDirections(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		schedtest.Check(t, func(s *schedtest.Scenario) {
			a, b := Pipe(1)
			b.SetReadDeadline(time.Now())
			s.Go("close", func(*schedtest.Actor) { a.Close() })
			s.Go("peer", func(*schedtest.Actor) {
				if _, e := b.Write([]byte{1}); e == io.ErrClosedPipe {
					if _, e := b.Read(make([]byte, 1)); e != io.EOF {
						panic("one direction closed before the other")
					}
				}
				b.Close()
			})
		}, schedtest.Options{})
	})
}

// TestWaitStopsTimer requires a read that finished before its deadline to
// leave no timer behind. The model could otherwise move the clock to it.
func TestWaitStopsTimer(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		schedtest.Check(t, func(s *schedtest.Scenario) {
			a, b := Pipe(1)
			b.SetReadDeadline(time.Now().Add(time.Hour))
			s.Go("write", func(*schedtest.Actor) { a.Write([]byte{1}) })
			s.Go("read", func(*schedtest.Actor) {
				if _, e := b.Read(make([]byte, 1)); e != nil {
					return
				}
				start := time.Now()
				b.SetReadDeadline(time.Time{})
				if time.Since(start) != 0 {
					panic("clock moved without a pending timer")
				}
			})
		}, schedtest.Options{})
	})
}

func TestExpiredRendezvous(t *testing.T) {
	schedtest.Run(t, testExpiredRendezvous)
}

func testExpiredRendezvous(t *testing.T) {
	schedtest.Check(t, func(s *schedtest.Scenario) {
		writer, reader := Pipe(0)
		s.Go("writer", func(*schedtest.Actor) {
			n, err := writer.Write([]byte{1, 2})
			if n != 1 || err != os.ErrDeadlineExceeded {
				panic("expired write succeeded")
			}
			writer.CloseWrite()
		})
		s.Go("reader", func(*schedtest.Actor) {
			var buf [1]byte
			if n, err := reader.Read(buf[:]); n != 1 || err != nil || buf[0] != 1 {
				panic("first byte")
			}
			writer.SetWriteDeadline(time.Now())
			if n, err := reader.Read(buf[:]); n != 0 || err != io.EOF {
				panic("accepted an expired offer")
			}
		})
	}, schedtest.Options{})
	a, b := Pipe(1)
	if n, err := a.Write([]byte{1}); n != 1 || err != nil {
		t.Fatal(n, err)
	}
	a.SetWriteDeadline(time.Now())
	if n, err := b.Read(make([]byte, 1)); n != 1 || err != nil {
		t.Fatal(n, err)
	}
}

// Empty calls check the direction's state without queuing behind a
// nonempty call that needs the peer to make progress.
func TestEmptyWhileBlocked(t *testing.T) {
	for _, capacity := range []int{0, 1} {
		synctest.Test(t, func(t *testing.T) {
			a, b := Pipe(capacity)
			defer b.Close()
			go a.Read(make([]byte, 1))
			go a.Write([]byte("ab"))
			synctest.Wait()
			if n, err := a.Read(nil); n != 0 || err != nil {
				t.Fatal(n, err)
			}
			if n, err := a.Write([]byte{}); n != 0 || err != nil {
				t.Fatal(n, err)
			}
			bufs := net.Buffers{nil}
			if n, err := a.WriteBuffers(&bufs); n != 0 || err != nil || len(bufs) != 0 {
				t.Fatal(n, err, bufs)
			}
			if err := a.SetDeadline(time.Now()); err != nil {
				t.Fatal(err)
			}
			if _, err := a.Read(nil); err != os.ErrDeadlineExceeded {
				t.Fatal(err)
			}
			if _, err := a.Write(nil); err != os.ErrDeadlineExceeded {
				t.Fatal(err)
			}
		})
	}
}

// TestQueuedDeadline needs virtual time to advance with two callers
// waiting for the same end. A goroutine waiting on a sync.Mutex would
// keep time stopped in a synctest bubble.
func TestQueuedDeadline(t *testing.T) {
	for _, capacity := range []int{0, 1} {
		synctest.Test(t, func(t *testing.T) {
			a, _ := Pipe(capacity)
			if err := a.SetDeadline(time.Now().Add(time.Hour)); err != nil {
				t.Fatal(err)
			}
			done := make(chan int)
			for range 2 {
				go func() {
					n, err := a.Read(make([]byte, 1))
					if n != 0 || err != os.ErrDeadlineExceeded {
						t.Error("read", n, err)
					}
					done <- 0
				}()
				go func() {
					n, err := a.Write([]byte("ab"))
					if err != os.ErrDeadlineExceeded {
						t.Error("write", n, err)
					}
					done <- n
				}()
			}
			synctest.Wait()
			at := time.Now().Add(time.Second)
			if err := a.SetDeadline(at); err != nil {
				t.Fatal(err)
			}
			n := 0
			for range 4 {
				n += <-done
			}
			if n != capacity || !time.Now().Equal(at) {
				t.Fatalf("wrote %d bytes by %v, want %d by %v", n, time.Now(), capacity, at)
			}
		})
	}
}

func TestQueuedWrites(t *testing.T) {
	for _, capacity := range []int{0, 1} {
		synctest.Test(t, func(t *testing.T) {
			a, b := Pipe(capacity)
			for _, data := range []string{"ab", "cd"} {
				go func() {
					if n, err := a.Write([]byte(data)); n != len(data) || err != nil {
						t.Error(n, err)
					}
				}()
				synctest.Wait()
			}
			buf := make([]byte, 4)
			if _, err := io.ReadFull(b, buf); err != nil || string(buf) != "abcd" {
				t.Fatalf("read %q, %v", buf, err)
			}
		})
	}
}

func TestQueuedWriteModel(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		schedtest.Check(t, func(s *schedtest.Scenario) {
			a, _ := Pipe(0)
			a.SetWriteDeadline(time.Now().Add(time.Second))
			write := func(*schedtest.Actor) {
				if n, err := a.Write([]byte{1}); n != 0 || err != os.ErrDeadlineExceeded {
					panic("write without a reader")
				}
			}
			s.Go("one", write)
			s.Go("two", write)
		}, schedtest.Options{})
	})
}

func TestRefillAfterPartialRead(t *testing.T) {
	a, b := Pipe(8)
	if _, err := a.Write([]byte("abcdefgh")); err != nil {
		t.Fatal(err)
	}
	var out [8]byte
	if n, err := b.Read(out[:3]); n != 3 || err != nil {
		t.Fatal(n, err)
	}
	if _, err := a.Write([]byte("ijk")); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Read(out[:1]); err != nil {
		t.Fatal(err)
	}
	if err := a.CloseWrite(); err != nil {
		t.Fatal(err)
	}
	if n, err := b.Read(out[:]); n != 7 || err != nil || string(out[:n]) != "efghijk" {
		t.Fatal(n, err, out)
	}
}

func TestFailWriteBoundary(t *testing.T) {
	for _, capacity := range []int{0, 2} {
		for _, parts := range [][]string{{"ab"}, {"a", "b"}, {"abc"}} {
			a, b := Pipe(capacity)
			a.FailWrite(2, io.ErrShortWrite)
			type result struct {
				data []byte
				err  error
			}
			read := make(chan result, 1)
			go func() {
				data, err := io.ReadAll(b)
				read <- result{data, err}
			}()
			for _, p := range parts {
				n, err := a.Write([]byte(p))
				if n != min(2, len(p)) || len(p) > 2 && err != io.ErrShortWrite || len(p) <= 2 && err != nil {
					t.Errorf("%d, %q: %d %v", capacity, p, n, err)
				}
			}
			if n, err := a.Write([]byte("c")); n != 0 || err != io.ErrShortWrite {
				t.Error(n, err)
			}
			a.CloseWrite()
			if got := <-read; got.err != nil || string(got.data) != "ab" {
				t.Fatalf("read %q, %v", got.data, got.err)
			}
		}
	}
}

type deadlineCase struct {
	write  bool
	buffer int
}

func checkClockDeadline(tc deadlineCase) {
	c, _ := Pipe(tc.buffer)
	op := c.Read
	if tc.write {
		op = c.Write
	}
	if err := c.SetDeadline(time.Now().Add(1<<63 - 1)); err != nil {
		panic(err)
	}
	if n, err := op([]byte{1, 2}); n != tc.buffer || err != os.ErrDeadlineExceeded {
		panic("missed deadline")
	}
	if _, err := op(nil); err != os.ErrDeadlineExceeded {
		panic("lost deadline")
	}
	if err := c.SetDeadline(time.Time{}); err != nil {
		panic(err)
	}
	if _, err := op(nil); err != nil {
		panic("deadline still set")
	}
}

func TestClockDeadline(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		// Read, rendezvous write and buffered write all wait on deadlines.
		for _, tc := range []deadlineCase{{}, {write: true}, {write: true, buffer: 1}} {
			m, err := schedtest.CompileCase(tc, func(s *schedtest.Scenario, tc deadlineCase) {
				s.Go("io", func(*schedtest.Actor) { checkClockDeadline(tc) })
			})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := m.Explore(schedtest.Options{Exhaustive: true, MaxSteps: 40}); err != nil {
				t.Fatal(err)
			}
			synctest.Test(t, func(*testing.T) { checkClockDeadline(tc) })
		}
	})
}

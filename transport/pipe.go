// Package transport provides bounded in-memory connections for schedule tests.
// Use small capacities and payloads to keep the state graph manageable.
//
// As with net.Pipe, operations on an endpoint after its own Close return
// io.ErrClosedPipe. After the peer closes, reads return the buffered
// bytes and then io.EOF, and writes return io.ErrClosedPipe. Setting a
// deadline returns io.ErrClosedPipe once this endpoint is closed, or once
// the peer is closed and its buffered bytes are read. Expired deadlines
// return os.ErrDeadlineExceeded.
//
// A pipe differs from net.Pipe in these ways:
//   - It can buffer bytes, and CloseRead, CloseWrite and FailWrite have no
//     net.Pipe counterpart. After CloseRead or CloseWrite alone, setting
//     either deadline still succeeds.
//   - An empty Read or Write on an open pipe returns at once. With net.Pipe
//     each waits for the peer, and an empty Write completes a waiting Read
//     with no bytes.
//   - Deadline errors are os.ErrDeadlineExceeded itself. net.Pipe wraps
//     them in a net.OpError, so compare with errors.Is.
//
// A pipe owns channels, so create it inside the synctest bubble or
// scenario that uses it. A pipe created outside a bubble blocks forever
// or panics when used inside one.
package transport

import (
	"io"
	"net"
	"os"
	"sync"
	"time"
)

// Conn is one endpoint. A direction has one reader and one writer at a
// time. Close and deadline changes can interrupt either of them.
type Conn struct {
	in, out *direction
	// both holds in and out in the same order for either endpoint.
	both *[2]direction
}

var _ net.Conn = (*Conn)(nil)

type pipeAddr struct{}

func (pipeAddr) Network() string { return "pipe" }
func (pipeAddr) String() string  { return "pipe" }

// A gate serializes nonempty calls. Unlike a mutex, a channel lets
// synctest advance the clock while another caller waits for the gate.
type gate chan struct{}

func (g gate) lock()   { g <- struct{}{} }
func (g gate) unlock() { <-g }

type direction struct {
	read, write                 gate
	mu                          sync.Mutex
	changed                     chan struct{}
	buf                         []byte
	head                        int // first unread byte in a reusable buffer
	limit                       int
	accepted                    int
	readClosed, writeClosed     bool
	failure                     error
	remaining                   int
	readDeadline, writeDeadline time.Time
}

// Pipe returns a full-duplex pair. Capacity is in bytes per direction.
// With zero capacity, Write waits for Read to accept each byte.
func Pipe(capacity int) (*Conn, *Conn) {
	if capacity < 0 {
		panic("transport: negative capacity")
	}
	both := new([2]direction)
	for i := range both {
		d := &both[i]
		d.read, d.write = make(gate, 1), make(gate, 1)
		d.limit = capacity
	}
	return &Conn{&both[0], &both[1], both}, &Conn{&both[1], &both[0], both}
}

// lockBoth locks the two directions in one fixed order, so calls on both
// endpoints cannot deadlock.
func (c *Conn) lockBoth() {
	c.both[0].mu.Lock()
	c.both[1].mu.Lock()
}

func (c *Conn) unlockBoth() {
	c.both[1].mu.Unlock()
	c.both[0].mu.Unlock()
}

func (d *direction) notify() {
	if d.changed != nil {
		close(d.changed)
		d.changed = nil
	}
}

// Waiters recheck the deadline after waking because it can change.
func (d *direction) wait(deadline *time.Time) {
	at := *deadline
	// Register under mu so a change between Unlock and the receive
	// still wakes us. Callers that never wait need no channel.
	if d.changed == nil {
		d.changed = make(chan struct{})
	}
	ch := d.changed
	d.mu.Unlock()
	var fired bool
	if at.IsZero() {
		<-ch
	} else {
		timer := time.NewTimer(time.Until(at))
		select {
		case <-ch:
		case <-timer.C:
			fired = true
		}
		// A waiter can wake many times before its deadline. A timer left
		// pending would stay in the model state until it fires.
		timer.Stop()
	}
	d.mu.Lock()
	// A virtual clock can fire the timer at its last tick before at.
	// Keep the deadline expired there instead of rearming it forever.
	// A concurrent SetDeadline may already have replaced it.
	if fired && *deadline == at && !expired(at) {
		*deadline = time.Now()
	}
}

func expired(at time.Time) bool { return !at.IsZero() && time.Since(at) >= 0 }

// Read reads buffered bytes written by the peer. It waits while the
// direction is empty and returns io.EOF after the peer calls CloseWrite
// and the buffer drains, even past the deadline. An empty Read reports
// the same errors but never waits.
func (c *Conn) Read(p []byte) (int, error) {
	d := c.in
	if len(p) != 0 {
		d.read.lock()
		defer d.read.unlock()
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	for {
		if d.readClosed {
			return 0, io.ErrClosedPipe
		}
		if d.writeClosed && len(d.buf) == 0 {
			return 0, io.EOF
		}
		if expired(d.readDeadline) {
			return 0, os.ErrDeadlineExceeded
		}
		if len(p) == 0 {
			return 0, nil
		}
		// An unbuffered writer may still be waking up to withdraw
		// its offer after the deadline.
		if len(d.buf) > 0 && (d.limit != 0 || !expired(d.writeDeadline)) {
			n := copy(p, d.buf[d.head:])
			// A short tail can point into a large allocation. Reuse
			// storage only for small pipes and keep consumed bytes
			// out of the model state.
			reuse := d.limit > 0 && d.limit <= 4096 && !d.writeClosed
			if reuse {
				clear(d.buf[d.head : d.head+n])
				d.head += n
				if d.head == len(d.buf) {
					d.buf = d.buf[:0]
					d.head = 0
				}
			} else {
				d.buf = d.buf[d.head+n:]
				d.head = 0
				if len(d.buf) == 0 {
					d.buf = nil
				}
			}
			if d.limit == 0 {
				d.accepted += n
				if d.failure != nil {
					d.remaining -= n
				}
			}
			d.notify()
			return n, nil
		}
		d.wait(&d.readDeadline)
	}
}

// FailWrite allows after more bytes across writes. A write ending at
// that boundary succeeds. A write crossing it accepts the remaining
// bytes and returns err. Further writes fail until FailWrite is called
// again, with nil to clear the error.
func (c *Conn) FailWrite(after int, err error) {
	if after < 0 {
		panic("transport: negative byte count")
	}
	d := c.out
	d.mu.Lock()
	defer d.mu.Unlock()
	d.remaining = after
	d.failure = err
	// A rendezvous can have an unconsumed offer while the writer sleeps.
	if d.limit == 0 && err != nil && len(d.buf) > after {
		d.buf = d.buf[:after]
	}
	d.notify()
}

// Write waits until the peer has room for p and returns the number of
// bytes accepted before an error. With zero capacity a byte counts as
// written once the peer reads it. An empty Write reports the same errors
// but never waits.
func (c *Conn) Write(p []byte) (int, error) {
	d := c.out
	if len(p) != 0 {
		d.write.lock()
		defer d.write.unlock()
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	n := 0
	// An empty write still reports a closed, expired or failed direction.
	for first := true; first || n < len(p); first = false {
		if d.readClosed || d.writeClosed {
			return n, io.ErrClosedPipe
		}
		if expired(d.writeDeadline) {
			return n, os.ErrDeadlineExceeded
		}
		if d.failure != nil && d.remaining == 0 {
			return n, d.failure
		}
		if len(p) == 0 {
			return 0, nil
		}
		space := d.limit - (len(d.buf) - d.head)
		if d.limit != 0 && space == 0 {
			d.wait(&d.writeDeadline)
			continue
		}
		if d.limit == 0 {
			space = len(p) - n
		}
		if d.failure != nil {
			space = min(space, d.remaining)
		}
		size := min(space, len(p)-n)
		if d.head > 0 && size > cap(d.buf)-len(d.buf) {
			copied := copy(d.buf, d.buf[d.head:])
			clear(d.buf[copied:])
			d.buf = d.buf[:copied]
			d.head = 0
		}
		d.buf = append(d.buf, p[n:n+size]...)
		d.notify()
		if d.limit == 0 {
			// Closing either side withdraws the offer. FailWrite trims
			// it to the remaining budget and reads consume both together.
			// Only a deadline can interrupt a nonempty offer.
			for len(d.buf) > 0 && !expired(d.writeDeadline) {
				d.wait(&d.writeDeadline)
			}
			d.buf = nil
			size = d.accepted
			d.accepted = 0
		}
		n += size
		if d.limit != 0 && d.failure != nil {
			d.remaining -= size
		}
	}
	return n, nil
}

// WriteBuffers writes bufs in order and consumes the successfully written
// prefix, including on error. net.Buffers.WriteTo does not call it, so
// call it directly to get this behavior.
func (c *Conn) WriteBuffers(bufs *net.Buffers) (int64, error) {
	var total int64
	for len(*bufs) > 0 {
		p := (*bufs)[0]
		n, err := c.Write(p)
		total += int64(n)
		if n == len(p) {
			(*bufs)[0] = nil
			*bufs = (*bufs)[1:]
		} else {
			(*bufs)[0] = p[n:]
		}
		if err != nil {
			return total, err
		}
	}
	return total, nil
}

// CloseWrite makes the peer read io.EOF after the buffered bytes. With
// zero capacity it withdraws a pending write offer.
func (c *Conn) CloseWrite() error {
	c.out.mu.Lock()
	defer c.out.mu.Unlock()
	c.out.closeWrite()
	return nil
}

func (d *direction) closeWrite() {
	d.writeClosed = true
	if d.limit == 0 || len(d.buf) == 0 {
		d.buf = nil
	}
	d.notify()
}

// CloseRead discards buffered input and makes later reads and the
// peer's writes return io.ErrClosedPipe.
func (c *Conn) CloseRead() error {
	c.in.mu.Lock()
	defer c.in.mu.Unlock()
	c.in.closeRead()
	return nil
}

func (d *direction) closeRead() {
	d.readClosed = true
	d.head = 0
	d.buf = nil
	d.notify()
}

// Close closes both directions of this endpoint in one step, so the peer
// never sees only one of them closed.
func (c *Conn) Close() error {
	c.lockBoth()
	defer c.unlockBoth()
	c.in.closeRead()
	c.out.closeWrite()
	return nil
}

// LocalAddr returns a placeholder address, like net.Pipe.
func (c *Conn) LocalAddr() net.Addr { return pipeAddr{} }

// RemoteAddr returns a placeholder address, like net.Pipe.
func (c *Conn) RemoteAddr() net.Addr { return pipeAddr{} }

// SetReadDeadline sets when pending and future reads fail with
// os.ErrDeadlineExceeded. A zero time clears it. A blocked Read
// observes the change.
func (c *Conn) SetReadDeadline(at time.Time) error { return c.setDeadline(at, true, false) }

// SetWriteDeadline sets when pending and future writes fail with
// os.ErrDeadlineExceeded. A zero time clears it.
func (c *Conn) SetWriteDeadline(at time.Time) error { return c.setDeadline(at, false, true) }

// SetDeadline sets both the read and write deadlines.
func (c *Conn) SetDeadline(at time.Time) error { return c.setDeadline(at, true, true) }

// setDeadline fails once either endpoint is closed, like net.Pipe. Bytes
// that the peer buffered before its Close can still be read, so until
// they are consumed the deadlines remain useful.
func (c *Conn) setDeadline(at time.Time, read, write bool) error {
	c.lockBoth()
	defer c.unlockBoth()
	closed := c.in.readClosed && c.out.writeClosed
	peerClosed := c.in.writeClosed && c.out.readClosed
	if closed || peerClosed && len(c.in.buf) == 0 {
		return io.ErrClosedPipe
	}
	if read {
		c.in.readDeadline = at
		c.in.notify()
	}
	if write {
		c.out.writeDeadline = at
		c.out.notify()
	}
	return nil
}

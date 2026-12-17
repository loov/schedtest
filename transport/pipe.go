// Package transport provides bounded in-memory connections for schedule tests.
// Use small capacities and payloads to keep the state graph manageable.
package transport

import (
	"context"
	"io"
	"net"
	"sync"
	"time"
)

// Conn is one endpoint. A direction has one reader and one writer at a
// time. Close and deadline changes can interrupt either of them.
type Conn struct{ in, out *direction }

type direction struct {
	read, write, mu             sync.Mutex
	changed                     chan struct{}
	buf                         []byte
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
		panic("negative capacity")
	}
	a := &direction{limit: capacity, changed: make(chan struct{})}
	b := &direction{limit: capacity, changed: make(chan struct{})}
	return &Conn{a, b}, &Conn{b, a}
}

func (d *direction) notify() {
	close(d.changed)
	d.changed = make(chan struct{})
}

// Waiters recheck the deadline after waking because it can change.
func (d *direction) wait(at time.Time) {
	ch := d.changed
	d.mu.Unlock()
	if at.IsZero() {
		<-ch
	} else {
		select {
		case <-ch:
		case <-time.After(-time.Since(at)):
		}
	}
	d.mu.Lock()
}

func expired(at time.Time) bool { return !at.IsZero() && time.Since(at) >= 0 }

func (c *Conn) Read(p []byte) (int, error) {
	d := c.in
	d.read.Lock()
	defer d.read.Unlock()
	d.mu.Lock()
	defer d.mu.Unlock()
	for {
		if d.readClosed {
			return 0, io.ErrClosedPipe
		}
		if expired(d.readDeadline) {
			return 0, context.DeadlineExceeded
		}
		if len(p) == 0 {
			return 0, nil
		}
		if len(d.buf) > 0 {
			n := copy(p, d.buf)
			d.buf = d.buf[n:]
			if len(d.buf) == 0 {
				d.buf = nil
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
		if d.writeClosed {
			return 0, io.EOF
		}
		d.wait(d.readDeadline)
	}
}

// FailWrite makes the next write fail after the specified number of
// additional bytes have been accepted. The error persists until cleared.
func (c *Conn) FailWrite(after int, err error) {
	if after < 0 {
		panic("negative byte count")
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

func (c *Conn) Write(p []byte) (int, error) {
	d := c.out
	d.write.Lock()
	defer d.write.Unlock()
	d.mu.Lock()
	defer d.mu.Unlock()
	n := 0
	for n < len(p) {
		if d.readClosed || d.writeClosed {
			return n, io.ErrClosedPipe
		}
		if expired(d.writeDeadline) {
			return n, context.DeadlineExceeded
		}
		if d.failure != nil && d.remaining == 0 {
			return n, d.failure
		}
		space := d.limit - len(d.buf)
		if d.limit != 0 && space == 0 {
			d.wait(d.writeDeadline)
			continue
		}
		if d.limit == 0 {
			space = len(p) - n
		}
		if d.failure != nil {
			space = min(space, d.remaining)
		}
		size := min(space, len(p)-n)
		d.buf = append(d.buf, p[n:n+size]...)
		d.notify()
		if d.limit == 0 {
			// Readers can consume any prefix. Withdraw the rest on interruption.
			d.accepted = 0
			for len(d.buf) > 0 && !d.readClosed && !d.writeClosed && !expired(d.writeDeadline) && !(d.failure != nil && d.remaining == 0) {
				d.wait(d.writeDeadline)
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

// WriteBuffers consumes the successfully written prefix, including on error.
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

func (c *Conn) CloseWrite() error {
	d := c.out
	d.mu.Lock()
	defer d.mu.Unlock()
	d.writeClosed = true
	if d.limit == 0 {
		d.buf = nil
	}
	d.notify()
	return nil
}

func (c *Conn) CloseRead() error {
	d := c.in
	d.mu.Lock()
	defer d.mu.Unlock()
	d.readClosed = true
	d.buf = nil
	d.notify()
	return nil
}

func (c *Conn) Close() error { c.CloseRead(); return c.CloseWrite() }

func (c *Conn) SetReadDeadline(at time.Time) error {
	d := c.in
	d.mu.Lock()
	defer d.mu.Unlock()
	d.readDeadline = at
	d.notify()
	return nil
}

func (c *Conn) SetWriteDeadline(at time.Time) error {
	d := c.out
	d.mu.Lock()
	defer d.mu.Unlock()
	d.writeDeadline = at
	d.notify()
	return nil
}

func (c *Conn) SetDeadline(at time.Time) error { c.SetReadDeadline(at); return c.SetWriteDeadline(at) }

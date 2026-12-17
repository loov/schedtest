package transport

import (
	"context"
	"io"
	"net"
	"testing"
	"time"

	"github.com/loov/schedtest"
)

func TestRendezvous(t *testing.T) {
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
}
func TestDeadline(t *testing.T) {
	schedtest.Check(t, func(s *schedtest.Scenario) {
		a, _ := Pipe(1)
		s.Go("write", func(*schedtest.Actor) {
			n, e := a.Write([]byte{1, 2})
			if n > 1 || e != context.DeadlineExceeded {
				panic("deadline")
			}
		})
		s.Go("deadline", func(*schedtest.Actor) { a.SetWriteDeadline(time.Now().Add(time.Millisecond)) })
	}, schedtest.Options{})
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
	b.Write([]byte("d"))
	b.Close()
	data, e = io.ReadAll(a)
	if e != nil || string(data) != "d" {
		t.Fatal(data, e)
	}
}

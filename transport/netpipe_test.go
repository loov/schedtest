package transport

import (
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

// pipeOp is one call on an end of a connection. Calls with the same slot
// never overlap, because one direction has one reader and one writer.
type pipeOp struct {
	name  string
	slot  string
	empty bool
	run   func(a, b net.Conn) string
}

func outcome(n int, err error) string {
	for _, e := range []error{io.EOF, io.ErrClosedPipe, os.ErrDeadlineExceeded} {
		// net.Pipe wraps the deadline error in a net.OpError.
		if errors.Is(err, e) {
			err = e
		}
	}
	return fmt.Sprint(n, " ", err)
}

func pipeOps() []pipeOp {
	var ops []pipeOp
	for _, end := range []string{"a", "b"} {
		pick := func(a, b net.Conn) net.Conn {
			if end == "a" {
				return a
			}
			return b
		}
		for _, size := range []int{0, 1, 2} {
			ops = append(ops, pipeOp{fmt.Sprintf("%s.Read(%d)", end, size), end + "read", size == 0, func(a, b net.Conn) string {
				p := make([]byte, size)
				n, err := pick(a, b).Read(p)
				return outcome(n, err) + " " + string(p[:n])
			}})
		}
		for _, data := range []string{"", "xyz"} {
			ops = append(ops, pipeOp{fmt.Sprintf("%s.Write(%d)", end, len(data)), end + "write", data == "", func(a, b net.Conn) string {
				return outcome(pick(a, b).Write([]byte(data)))
			}})
		}
		ops = append(ops, pipeOp{end + ".Close", end + "close", false, func(a, b net.Conn) string {
			return outcome(0, pick(a, b).Close())
		}})
	}
	// The ends are symmetric, so changing the deadlines of one is enough.
	for _, name := range []string{"past", "now", "soon", "never"} {
		when := func() time.Time {
			return map[string]time.Time{
				"past": time.Now().Add(-time.Second),
				"now":  time.Now(),
				"soon": time.Now().Add(time.Second),
			}[name]
		}
		ops = append(ops,
			pipeOp{"a.SetDeadline(" + name + ")", "set", false, func(a, b net.Conn) string { return outcome(0, a.SetDeadline(when())) }},
			pipeOp{"a.SetReadDeadline(" + name + ")", "set", false, func(a, b net.Conn) string { return outcome(0, a.SetReadDeadline(when())) }},
			pipeOp{"a.SetWriteDeadline(" + name + ")", "set", false, func(a, b net.Conn) string { return outcome(0, a.SetWriteDeadline(when())) }},
		)
	}
	return ops
}

// pipeTrace starts each call in turn and records the results of all calls
// after each one. It ends by letting deadlines pass and closing both ends.
// It stops early after an empty call that the open connection could serve,
// because net.Pipe waits for the peer there and transport does not.
func pipeTrace(t *testing.T, seq []pipeOp, pipe func() (net.Conn, net.Conn)) (trace string, stopped bool) {
	synctest.Test(t, func(t *testing.T) {
		a, b := pipe()
		var out strings.Builder
		var mu sync.Mutex
		results := make([]string, len(seq))
		result := func(i int) string {
			mu.Lock()
			defer mu.Unlock()
			return results[i]
		}
		set := func(i int, r string) {
			mu.Lock()
			defer mu.Unlock()
			results[i] = r
		}
		busy := map[string]int{}
		record := func() {
			synctest.Wait()
			mu.Lock()
			defer mu.Unlock()
			fmt.Fprintf(&out, "%q\n", results)
		}
		for i, op := range seq {
			if j, ok := busy[op.slot]; ok && result(j) == "blocked" {
				set(i, "skipped")
				continue
			}
			busy[op.slot] = i
			set(i, "blocked")
			go func() { set(i, op.run(a, b)) }()
			synctest.Wait()
			if r := result(i); op.empty && (r == "blocked" || strings.HasPrefix(r, outcome(0, nil))) {
				fmt.Fprintf(&out, "empty call %d not refused\n", i)
				a.Close()
				b.Close()
				synctest.Wait()
				trace = out.String()
				stopped = true
				return
			}
			record()
		}
		time.Sleep(2 * time.Second)
		record()
		a.Close()
		record()
		b.Close()
		record()
		trace = out.String()
	})
	return trace, stopped
}

// TestMatchesNetPipe runs every sequence of up to three calls on net.Pipe
// and on a pipe without capacity, and requires the same results.
func TestMatchesNetPipe(t *testing.T) {
	ops := pipeOps()
	failures := 0
	var visit func([]pipeOp)
	visit = func(seq []pipeOp) {
		want, wantStopped := pipeTrace(t, seq, net.Pipe)
		got, gotStopped := pipeTrace(t, seq, func() (net.Conn, net.Conn) { return Pipe(0) })
		if got != want || gotStopped != wantStopped {
			var names []string
			for _, op := range seq {
				names = append(names, op.name)
			}
			t.Errorf("%s:\nnet.Pipe\n%stransport\n%s", strings.Join(names, ", "), want, got)
			// Longer sequences would repeat the same difference.
			if failures++; failures == 20 {
				t.FailNow()
			}
			return
		}
		if gotStopped || len(seq) == 3 {
			return
		}
		for _, op := range ops {
			visit(append(seq[:len(seq):len(seq)], op))
		}
	}
	visit(nil)
}

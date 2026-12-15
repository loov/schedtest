// Package rowbuffer assembles two columns into rows in a bounded ring.
package rowbuffer

import "sync"

//go:generate go run ../../cmd/schedgen -in actors.go -out frames.go

const (
	rows     = 3
	capacity = 2
)

// Each writer owns a column. Readers share a cursor and take complete
// rows in order. Row three reuses the first slot.
type Buffer struct {
	mu            sync.Mutex
	ready, space  sync.Cond
	writers       int
	written       [2]int
	data          [capacity][2]int
	next          int
	output        [rows][2]int
	reason        string
	stoppedAt     int
	stoppedWrites [2]int
}

//schedtest:actor
func (b *Buffer) Write() {
	b.mu.Lock()
	column := b.writers
	b.writers++
	b.mu.Unlock()

	row := 0
	for row < rows {
		b.mu.Lock()
		for row-b.next == capacity && b.reason == "" {
			b.space.Wait()
		}
		if b.reason != "" {
			b.mu.Unlock()
			return
		}
		b.data[row%capacity][column] = 10*(row+1) + column
		row++
		b.written[column] = row
		b.ready.Broadcast()
		b.mu.Unlock()
	}
}

//schedtest:actor
func (b *Buffer) Read() {
	b.mu.Lock()
	defer b.mu.Unlock()
	for b.next < rows && b.reason == "" {
		if b.written[0] <= b.next || b.written[1] <= b.next {
			b.ready.Wait()
		} else {
			b.output[b.next] = b.data[b.next%capacity]
			b.next++
			b.space.Broadcast()
			if b.next == rows {
				// Wake the other reader so it can observe completion.
				b.ready.Broadcast()
				return
			}
			b.mu.Unlock()
			b.mu.Lock()
		}
	}
}

// The first cause wins. Both readers and writers may be asleep.
func (b *Buffer) stop() {
	b.stoppedAt = b.next
	b.stoppedWrites = b.written
	b.space.Broadcast()
	b.ready.Broadcast()
}

//schedtest:actor
func (b *Buffer) Cancel() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.reason == "" && b.next < rows {
		b.reason = "cancelled"
		b.stop()
	}
}

//schedtest:actor
func (b *Buffer) Timeout() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.reason == "" && b.next < rows {
		b.reason = "timeout"
		b.stop()
	}
}

//schedtest:scenario Transfer Write*2 Read*2
//schedtest:scenario Interruptible Write*2 Read*2 Cancel Timeout@1ms

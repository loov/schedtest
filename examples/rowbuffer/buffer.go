// Package rowbuffer assembles two columns into rows in a bounded ring.
package rowbuffer

import "sync"

const (
	rows     = 3
	capacity = 2
)

// Buffer assembles rows in a two-slot ring. Each writer owns one column and
// readers share a cursor, so the third row reuses the first slot. Create
// one with NewBuffer.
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

// Write claims a column and fills it in row order, waiting for readers to free
// space. Call it from exactly two goroutines. A third call has no column to
// claim and panics.
func (b *Buffer) Write() {
	b.mu.Lock()
	if b.writers == len(b.written) {
		b.mu.Unlock()
		panic("rowbuffer: both columns already claimed")
	}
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

// Read copies complete rows to the output in order until the transfer finishes
// or stops.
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

// stop records where the first stop occurred and wakes readers and writers.
func (b *Buffer) stop() {
	b.stoppedAt = b.next
	b.stoppedWrites = b.written
	b.space.Broadcast()
	b.ready.Broadcast()
}

// Cancel stops an unfinished transfer unless a timeout already won.
func (b *Buffer) Cancel() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.reason == "" && b.next < rows {
		b.reason = "cancelled"
		b.stop()
	}
}

// Timeout stops an unfinished transfer unless cancellation already won.
func (b *Buffer) Timeout() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.reason == "" && b.next < rows {
		b.reason = "timeout"
		b.stop()
	}
}

// NewBuffer returns an empty buffer ready for readers and writers.
func NewBuffer() *Buffer {
	b := new(Buffer)
	b.ready.L = &b.mu
	b.space.L = &b.mu
	return b
}

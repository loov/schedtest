package schedtest

import (
	"encoding/binary"
	"sync"
	"sync/atomic"
)

// Index returns the word address of slice element j and panics if j is out of
// bounds.
func (e *Executor) Index(id, j, width int64) int64 {
	if id == 0 || j < 0 || j >= e.values[id][1] {
		panic(indexError(j, e.Len(id)))
	}
	return e.values[id][0] + j*width
}

// Len reads a packed slice's length, treating a nil slice as empty.
func (e *Executor) Len(id int64) int64 {
	if id == 0 {
		return 0
	}
	return e.values[id][1]
}

// NilDereference panics with the runtime error of a nil field address, which
// the model can recover like the interpreter's own.
func (e *Executor) NilDereference() { panic(nilDereference) }

// registerBlock executes a straight-line run of instructions on the current
// frame's registers.
type registerBlock func(*Executor, *int, []int64, []int64)

var compiled sync.Map
var haveBlocks atomic.Bool

// RegisterBlock installs a block emitted by schedtest -compiled.
func RegisterBlock(key string, fn func(*Executor, *int, []int64, []int64)) {
	compiled.Store(key, registerBlock(fn))
	haveBlocks.Store(true)
}

// blocks matches whole instruction sequences. Each block reads literals from
// its own function because interned IDs vary between machines.
func (f *function) blocks(visit func(int, string, []instruction)) {
	for start := 0; start < len(f.fast); {
		end := start
		var key []byte
		for end < len(f.fast) && end-start < 64 {
			op := f.fast[end]
			if op.kind < address || op.kind >= nativeBlock {
				break
			}
			key = append(key, byte(op.kind))
			for _, arg := range [...]int32{op.dst, op.x, op.y, int32(op.aux)} {
				key = binary.LittleEndian.AppendUint32(key, uint32(arg))
			}
			end++
		}
		if end-start >= 2 {
			visit(start, string(key), f.fast[start:end])
		}
		start = max(start+1, end)
	}
}

// bindBlocks attaches generated code to matching instruction sequences in f.
func (p *program) bindBlocks(f *function) {
	f.blocks(func(pc int, key string, ops []instruction) {
		if block, ok := compiled.Load(key); ok {
			if f.native == nil {
				f.native = make([]registerBlock, len(f.code))
			}
			f.native[pc] = block.(registerBlock)
			f.fast[pc] = instruction{kind: nativeBlock, x: int32(len(ops))}
			p.boundBlocks++
		}
	})
}

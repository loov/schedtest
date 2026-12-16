package schedtest

import (
	"encoding/binary"
	"sync"
	"sync/atomic"
)

// Executor gives a compiled block the same checked memory operations
// as the interpreter, including stack addressing and access tracking.
type Executor vm

func (e *Executor) Load(addr int64) int64 { return (*vm)(e).get(addr) }
func (e *Executor) Store(addr, x int64)   { (*vm)(e).put(addr, x) }

func (e *Executor) Index(id, j, width int64) int64 {
	if id == 0 || j < 0 || j >= e.values[id][1] {
		panic("index out of range")
	}
	return e.values[id][0] + j*width
}

func (e *Executor) Len(id int64) int64 {
	if id == 0 {
		return 0
	}
	return e.values[id][1]
}

type registerBlock func(*Executor, *int, []int64, []int64)

var compiled sync.Map
var haveBlocks atomic.Bool

// RegisterBlock installs a block emitted by schedtest -compiled.
func RegisterBlock(key string, fn func(*Executor, *int, []int64, []int64)) {
	compiled.Store(key, registerBlock(fn))
	haveBlocks.Store(true)
}

// Match the complete instruction sequence. Literals are read from
// the executing function because interned IDs depend on the machine.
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
			for _, arg := range [...]int32{op.dst, op.x, op.y, op.aux} {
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

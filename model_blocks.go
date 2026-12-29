package schedtest

import (
	"encoding/binary"
	"go/token"
	"go/types"
	"sync"
	"sync/atomic"
)

// Index returns the word address of slice element j and panics if j is out of
// bounds.
func (e *Executor) Index(id, j, width int64) int64 {
	if id == 0 || j < 0 || j >= e.values[id][1] {
		panic(e.indexError(j, e.Len(id)))
	}
	return e.values[id][0] + j*width
}

// ArrayIndex returns the word address of element j in a pointer to an
// array. Check the pointer before the index, including for empty arrays.
func (e *Executor) ArrayIndex(base, j, n, width int64) int64 {
	if base == 0 {
		panic(nilDereference)
	}
	if j < 0 || j >= n {
		panic(e.indexError(j, n))
	}
	return base + j*width
}

// Slice returns the base address and length of a packed slice, which
// generated code bounds-checks itself before it calls Index to panic.
func (e *Executor) Slice(id int64) (base, n int64) {
	if id == 0 {
		return 0, 0
	}
	v := e.values[id]
	return v[0], v[1]
}

// ReadPage returns the heap page that holds addr when generated code may
// read the rest of that page without calling Load: the page lies wholly
// inside the heap and past the scratch words, and no reduction probe,
// access tracking or history watches reads. Otherwise it returns nil
// and an index no address shifts to.
func (e *Executor) ReadPage(addr int64) (*[16]int64, uint64) {
	base := addr &^ 15
	if base < 16 || addr >= stackBase || base+16 > e.size || base < int64(len(e.scratchWords)) ||
		e.work != nil && e.work.record != nil || e.tracking != nil || e.log != nil {
		return nil, ^uint64(0)
	}
	if e.flat != nil {
		return (*[16]int64)(e.flat[base : base+16]), uint64(addr) >> pageShift
	}
	return (*[16]int64)(e.pageAt(addr)), uint64(addr) >> pageShift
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

// CountOnPanic is deferred by generated code. A panic skips the normal
// return of the instruction count. A recovering actor still needs to
// charge the instructions that ran before the one that panicked.
func (e *Executor) CountOnPanic(pc *int, first int) {
	if cause := recover(); cause != nil {
		e.compiledPrefix = *pc - first
		panic(cause)
	}
}

// registerBlock executes a straight-line run of instructions on the current
// frame's registers.
type registerBlock func(*Executor, *int, []int64, []int64)

var compiled sync.Map
var haveBlocks atomic.Bool

// RegisterBlock installs a block emitted by schedtest -compiled.
func RegisterBlock(key string, fn func(*Executor, *int, []int64, []int64)) {
	if compiledOnly {
		return
	}
	compiled.Store(key, registerBlock(fn))
	haveBlocks.Store(true)
}

// blocks matches whole instruction sequences. Each block reads literals from
// its own function because interned IDs vary between machines.
func (f *function) blocks(visit func(int, string, []instruction)) {
	for start := 0; start < len(f.fast); {
		end := start
		key := []byte("B2")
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

// registerRegion executes register instructions of one function,
// following its jumps and branches, until control reaches an instruction
// it does not cover or the budget of instructions runs out. It returns
// the number of instructions it ran.
type registerRegion func(e *Executor, pc *int, r, k []int64, budget int) int

var compiledRegions sync.Map

// RegisterRegion installs a function region emitted by schedtest -compiled.
func RegisterRegion(key string, fn func(e *Executor, pc *int, r, k []int64, budget int) int) {
	if compiledOnly {
		return
	}
	compiledRegions.Store(key, registerRegion(fn))
	haveBlocks.Store(true)
}

// inRegion reports whether generated region code can run op.
func inRegion(op instruction) bool {
	if op.kind != narrowInteger {
		return op.kind >= address && op.kind < nativeBlock || op.kind == jump || op.kind == branchOp || op.kind == arrayAddress
	}
	// These operations have the same low bits at every width. Division,
	// shifts and ordered comparisons need separate signedness rules.
	switch types.BasicKind(op.aux >> 8) {
	case types.Int, types.Int8, types.Int16, types.Int32, types.Int64, types.Uint, types.Uint8, types.Uint16, types.Uint32, types.Uint64, types.Uintptr:
		switch token.Token(op.aux & 0xff) {
		case token.ADD, token.SUB, token.MUL, token.AND, token.OR, token.XOR, token.AND_NOT:
			return true
		}
	}
	return false
}

// regionKey encodes the register code of f with its branches and phi
// moves. It reports false when f has no branch to compile, which leaves
// it to straight-line blocks.
func (f *function) regionKey() (string, bool) {
	key := binary.LittleEndian.AppendUint64([]byte("R4"), uint64(len(f.fast)))
	branches, ops := 0, 0
	for _, op := range f.fast {
		if !inRegion(op) {
			key = append(key, 0)
			continue
		}
		ops++
		if op.kind == jump || op.kind == branchOp {
			branches++
		}
		key = append(key, byte(op.kind))
		for _, arg := range [...]int32{op.dst, op.x, op.y, int32(op.aux)} {
			key = binary.LittleEndian.AppendUint32(key, uint32(arg))
		}
		if op.kind == arrayAddress {
			shape := f.arrays[op.aux]
			key = binary.LittleEndian.AppendUint64(key, uint64(shape.n))
			key = binary.LittleEndian.AppendUint64(key, uint64(shape.size))
		}
	}
	for _, edge := range f.edges {
		key = binary.LittleEndian.AppendUint32(key, uint32(edge.pc))
		key = append(key, byte(len(edge.moves)))
		for _, m := range edge.moves {
			key = binary.LittleEndian.AppendUint32(key, uint32(m.dst))
			key = binary.LittleEndian.AppendUint32(key, uint32(m.src))
		}
	}
	return string(key), branches > 0 && ops >= 4
}

// bindBlocks attaches generated code to matching instruction sequences in f.
func (p *program) bindBlocks(f *function) {
	if key, ok := f.regionKey(); ok {
		if region, ok := compiledRegions.Load(key); ok {
			f.region = region.(registerRegion)
			for pc, op := range f.fast {
				if inRegion(op) {
					f.fast[pc] = instruction{kind: nativeRegion}
				}
			}
			p.boundBlocks++
			return
		}
	}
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

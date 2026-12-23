package schedtest

import "golang.org/x/tools/go/ssa"

func (v *Executor) scratchSlice(x ssa.Value) {
	if v.mode != inSetup {
		panic("Scratch belongs in scenario setup")
	}
	base, n, _, size := v.slice(x)
	if n > 0 {
		if base <= 0 || base >= v.size || n*size > v.size-base {
			panic("Scratch requires a shared slice")
		}
		v.scratchRanges = append(v.scratchRanges, object{base, n * size, nil})
	}
}

// Check overlaps after setup so the order of Scratch and Lanes is irrelevant.
// Zero marks ordinary memory, one unreadable scratch and two written scratch.
func (s *image) initScratch() {
	if len(s.scratchRanges) == 0 {
		return
	}
	s.scratchWords = make([]byte, s.fixedEnd)
	for _, tmp := range s.scratchRanges {
		if l := s.indexed; l != nil {
			for _, c := range l.columns {
				if tmp.base < c.base+c.size*int64(l.n) && c.base < tmp.base+tmp.size {
					panic("Scratch overlaps Lanes")
				}
			}
		}
		for j := range tmp.size {
			addr := tmp.base + j
			if s.scratchWords[addr] != 0 {
				panic("overlapping Scratch declarations")
			}
			s.scratchWords[addr] = 2
			s.scratchDirty = append(s.scratchDirty, addr)
		}
	}
	s.resetScratch()
}

// Clear the words before collection so stale pointers cannot keep objects
// alive. The mask still rejects reads until the next write.
// Only words written since the last reset need clearing.
func (s *image) resetScratch() {
	for _, addr := range s.scratchDirty {
		s.store(addr, 0)
		s.scratchWords[addr] = 1
	}
	s.scratchDirty = s.scratchDirty[:0]
}

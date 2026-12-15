package model

import (
	"math/rand/v2"
	"slices"
	"testing"
)

func TestPageRollback(t *testing.T) {
	p := &program{pages: map[page]word{}}
	p.intern(page{})
	s := &image{program: p}
	rng := rand.New(rand.NewPCG(1234, 5678))
	for range 20 {
		n := s.fork(-1)
		data := map[word]word{}
		for range 50 {
			i := word(rng.IntN(maxWords))
			data[i] = rng.Int64()
			n.store(i, data[i])
		}
		n.commitPages()
		for i, x := range data {
			if s.load(i) != 0 || n.load(i) != x {
				t.Fatalf("address %d", i)
			}
			n.store(i, 0)
		}
		n.commitPages()
		if n.root != s.root {
			t.Fatal("zero pages survived rollback")
		}
	}
}

func TestSiblingPages(t *testing.T) {
	var want []page
	for start := range 5 {
		p := &program{pages: map[page]word{}}
		p.intern(page{})
		s := &image{program: p}
		for j := range 5 {
			i := word(1 + (j+start)%5)
			s.store(i*16, i+30)
		}
		s.commitPages()
		// Zero page, five leaves and four ancestors.
		if len(p.blocks) != 10 {
			t.Fatal(len(p.blocks))
		}
		if start == 0 {
			want = p.blocks
		}
		if !slices.Equal(p.blocks, want) {
			t.Fatal("unstable page IDs")
		}
	}
}

func TestRegisterSnapshots(t *testing.T) {
	p := &program{values: [][]word{nil}, tuples: map[string]word{}}
	fn := &function{keep: make([]*registerLayout, 1), live: [][]uint64{{0xff << 1}}}
	save := func(values ...word) word {
		input := append([]word{123}, values...)
		id := p.saveRegisters(&frame{function: fn, regs: input})
		got := fn.keep[0].restore(p.values[id], len(input))
		if got[0] != 0 || !slices.Equal(got[1:], values) {
			t.Fatal(got, values)
		}
		return id
	}
	base := save(1, 2, 3, 4, 5, 6, 7, 8)
	diff := save(1, 2, 3, 0, 5, 6, 7, 8)
	dense := save(8, 7, 6, 5, 4, 3, 2, 1)
	if len(p.values[diff]) != 2 || len(p.values[dense]) != 8 || save(1, 2, 3, 4, 5, 6, 7, 8) != base {
		t.Fatal(p.values)
	}
}

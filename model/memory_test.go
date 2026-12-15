package model

import (
	"math/rand/v2"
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

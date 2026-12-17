package protocol

import (
	"errors"
	"reflect"
	"testing"
)

func TestPacked(t *testing.T) {
	var p packed
	keys := []uint64{0, ^uint64(0), 1 << 63}
	for i := range 150000 {
		keys = append(keys, uint64(i+1)<<17)
	}
	for i, k := range keys {
		if _, ok := p.get(k); ok {
			t.Fatal("alias", k)
		}
		p.set(k, 128)
		p.set(k, uint8(i%128))
	}
	for i, k := range keys {
		if v, ok := p.get(k); !ok || v != uint8(i%128) {
			t.Fatal(i, k, v, ok)
		}
	}
}

func TestExplore64(t *testing.T) {
	m := Model[int]{Next: func(s int, n *Steps[int]) {
		if s < 100 {
			n.Add("step", s+1, true)
			n.Add("skip", s+2, true)
		}
	}}
	for i := range 7 {
		m.Progress = append(m.Progress, Response[int]{"response", nil, func(s int) bool { return s >= 100+i }})
	}
	opts := Options64[int]{Key: func(parent *int, pk uint64, s *int) uint64 {
		if parent != nil && pk != uint64(*parent) {
			t.Fatal("wrong parent key")
		}
		return uint64(*s)
	}}
	a, aerr := m.Explore()
	b, berr := Explore64(m, opts)
	if b.TableBytes == 0 {
		t.Fatal("missing storage count")
	}
	b.TableBytes = 0
	if aerr == nil || berr == nil || !reflect.DeepEqual(a, b) {
		t.Fatal(a, b)
	}
	stop := errors.New("stop")
	opts.Every = 10
	opts.Report = func(s Stats) error {
		if s.States != 10 || s.TableBytes == 0 {
			t.Fatal(s)
		}
		return stop
	}
	if _, err := Explore64(m, opts); !errors.Is(err, stop) {
		t.Fatal(err)
	}
	opts.Report = nil
	m.Next = func(s int, n *Steps[int]) { n.Add("cycle", s, true) }
	if r, _ := Explore64(m, opts); r.Violation != "cycle in acyclic protocol" {
		t.Fatal(r)
	}
	m.Progress = append(m.Progress, m.Progress[0])
	if _, err := Explore64(m, opts); err == nil {
		t.Fatal("accepted eight responses")
	}
}

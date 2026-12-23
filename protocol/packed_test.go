package protocol

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"reflect"
	"strings"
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
		if _, ok := p.claim(k, 128); ok {
			t.Fatal("already claimed", k)
		}
		if old, ok := p.claim(k, 99); !ok || old != 128 {
			t.Fatal("overwritten visit", k, old)
		}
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
		m.Progress = append(m.Progress, Response[int]{fmt.Sprint("response", i), nil, func(s int) bool { return s >= 100+i }})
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
	m.Progress = append(m.Progress, Response[int]{"eighth", nil, m.Progress[0].Then})
	if _, err := Explore64(m, opts); err == nil {
		t.Fatal("accepted eight responses")
	}
}

func TestResume(t *testing.T) {
	m := Model[int]{Next: func(s int, n *Steps[int]) {
		if s < 2000 {
			n.Add("step", s+1, true)
			n.Add("skip", s+2, true)
		}
	}, Progress: []Response[int]{{"finish", nil, func(s int) bool { return s >= 2000 }}}}
	c := Checkpoint{ID: "first", File: t.TempDir() + "/search"}
	opts := Options64[int]{Key: func(_ *int, _ uint64, s *int) uint64 { return uint64(*s) }, Checkpoint: &c, Every: 1000}
	stop := errors.New("stop")
	opts.Report = func(Stats) error { return stop }
	if _, err := Explore64(m, opts); !errors.Is(err, stop) {
		t.Fatal(err)
	}
	opts.Report = nil
	c.ID = "second"
	if _, err := Explore64(m, opts); err == nil {
		t.Fatal("accepted different model")
	}
	c.ID = "first"
	visited := 0
	m.Observe = func(int, []Step) { visited++ }
	r, err := Explore64(m, opts)
	if err != nil || r.States != 2002 || r.Edges != 4000 || visited != 1002 {
		t.Fatal(r, visited, err)
	}
	if err := os.WriteFile(c.File, make([]byte, 100), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Explore64(m, opts); err == nil {
		t.Fatal("accepted corrupt checkpoint")
	}
}

func TestResumeCoverage(t *testing.T) {
	m := Model[int]{Next: func(s int, n *Steps[int]) {
		if s == 0 {
			n.Add("left", 1, true)
			n.Add("right", 2, true)
		}
	}, Cover: []Goal[int]{
		{"initial", func(s int) bool { return s == 0 }},
		{"left", func(s int) bool { return s == 1 }},
		{"right", func(s int) bool { return s == 2 }},
	}}
	want, err := m.Explore()
	if err != nil || len(want.Covered) != 3 {
		t.Fatal(want, err)
	}
	stop := errors.New("pause")
	opts := Options64[int]{Key: func(_ *int, _ uint64, s *int) uint64 { return uint64(*s) }, Every: 1, Checkpoint: &Checkpoint{ID: "goals", File: t.TempDir() + "/search"}, Report: func(Stats) error { return stop }}
	for range 3 {
		if _, err := Explore64(m, opts); !errors.Is(err, stop) {
			t.Fatal(err)
		}
	}
	m.Observe = func(int, []Step) { t.Fatal("revisited completed state") }
	got, err := Explore64(m, opts)
	if err != nil || !reflect.DeepEqual(got.Covered, want.Covered) {
		t.Fatal(got, err)
	}
	m.Cover[1].Name = "changed"
	if _, err := Explore64(m, opts); err == nil {
		t.Fatal("accepted changed goals")
	}
	m.Observe = nil
	m.Cover[1].Holds = func(int) bool { return false }
	if _, err := m.Explore(); err == nil {
		t.Fatal("missing coverage")
	}
}

func TestCheckpointKeys(t *testing.T) {
	m := Model[int]{Next: func(s int, n *Steps[int]) {
		if s < 10 {
			n.Add("step", s+1, true)
		}
	}}
	var loaded []byte
	c := Checkpoint{ID: "keys", File: t.TempDir() + "/search",
		SaveKeys: func() ([]byte, error) { return []byte("dictionary"), nil },
		LoadKeys: func(b []byte) error { loaded = b; return nil },
	}
	stop := errors.New("stop")
	opts := Options64[int]{Key: func(_ *int, _ uint64, s *int) uint64 { return uint64(*s) }, Every: 5, Checkpoint: &c, Report: func(Stats) error { return stop }}
	if _, err := Explore64(m, opts); !errors.Is(err, stop) {
		t.Fatal(err)
	}
	opts.Report = nil
	if _, err := Explore64(m, opts); err != nil || string(loaded) != "dictionary" {
		t.Fatal(string(loaded), err)
	}
	failed := errors.New("keys")
	c.SaveKeys = func() ([]byte, error) { return nil, failed }
	c.File += "2"
	if _, err := Explore64(m, opts); !errors.Is(err, failed) {
		t.Fatal(err)
	}
}

func TestCheckpointRejectsInvalidData(t *testing.T) {
	file := t.TempDir() + "/search"
	c := Checkpoint{ID: "bad", File: file}
	m := Model[int]{Next: func(int, *Steps[int]) {}}
	opts := Options64[int]{Key: func(_ *int, _ uint64, s *int) uint64 { return uint64(*s) }, Every: 1, Checkpoint: &c}

	// A checksummed entry with response bits outside the model's range.
	var p packed
	p.set(1, 200)
	if err := c.save(&p, Stats{States: 1}, 0, nil, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := Explore64(m, opts); err == nil || !strings.Contains(err.Error(), "invalid checkpoint entry") {
		t.Fatal(err)
	}

	// Garbage with a valid checksum must fail to decode.
	garbage := []byte("not a gob stream")
	sum := sha256.Sum256(garbage)
	if err := os.WriteFile(file, append(garbage, sum[:]...), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Explore64(m, opts); err == nil {
		t.Fatal("accepted corrupt gob")
	}
}

func TestResumeReplaysWitnesses(t *testing.T) {
	m := Model[int]{Next: func(s int, n *Steps[int]) {
		if s == 0 {
			n.Add("left", 1, true)
			n.Add("right", 2, true)
		}
	}, Cover: []Goal[int]{{"left", func(s int) bool { return s == 1 }}}}
	stop := errors.New("pause")
	opts := Options64[int]{Key: func(_ *int, _ uint64, s *int) uint64 { return uint64(*s) }, Every: 1, Checkpoint: &Checkpoint{ID: "goals", File: t.TempDir() + "/search"}, Report: func(Stats) error { return stop }}
	for range 2 {
		if _, err := Explore64(m, opts); !errors.Is(err, stop) {
			t.Fatal(err)
		}
	}
	// Same goal name, different model: the saved witness no longer holds.
	m.Cover[0].Holds = func(s int) bool { return s == 2 }
	opts.Report = nil
	if _, err := Explore64(m, opts); err == nil {
		t.Fatal("accepted a stale coverage witness")
	}
}

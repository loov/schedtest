package protocol

import "fmt"

// Options64 configures an exact search with at most seven responses.
// Key must distinguish every distinct state. It may reuse parts of parentKey
// when parent is non-nil. Treat the state pointers as read-only and temporary.
type Options64[S comparable] struct {
	Key func(parent *S, parentKey uint64, state *S) uint64
	// Report runs every Every completed states. Returning an error stops the search.
	// A checkpoint is saved at the same interval and writes the whole visited
	// table each time, so a small Every makes the search quadratic.
	Every      int
	Report     func(Stats) error
	Checkpoint *Checkpoint
}

// Stats counts completed states, their outgoing transitions and the backing
// storage of the visited table. It excludes the model's own key storage.
type Stats struct {
	States, Edges int
	TableBytes    int64
}

// Explore64 packs the key and response bits into one word per occupied slot.
func Explore64[S comparable](m Model[S], opts Options64[S]) (Result, error) {
	if err := m.validate(7); err != nil {
		return Result{}, err
	}
	if opts.Key == nil || opts.Every < 0 || opts.Report != nil && opts.Every == 0 {
		return Result{}, fmt.Errorf("protocol: invalid key or report interval")
	}
	memo := new(packed)
	var start Stats
	var covered map[string][]Step
	report := opts.Report
	if c := opts.Checkpoint; c != nil {
		if c.File == "" || c.ID == "" || opts.Every <= 0 || (c.SaveKeys == nil) != (c.LoadKeys == nil) {
			return Result{}, fmt.Errorf("protocol: invalid checkpoint configuration")
		}
		var goals []string
		for _, g := range m.Cover {
			goals = append(goals, g.Name)
		}
		if len(goals) > 0 {
			covered = make(map[string][]Step)
		}
		var err error
		start, err = c.load(memo, len(m.Progress), m.Limit, goals, covered)
		if err != nil {
			return Result{}, err
		}
		for _, g := range m.Cover {
			path, ok := covered[g.Name]
			if !ok {
				continue
			}
			if s, err := m.Replay(path); err != nil || !g.Holds(s) {
				return Result{}, fmt.Errorf("protocol: checkpoint witness for goal %q does not hold", g.Name)
			}
		}
		report = func(s Stats) error {
			if err := c.save(memo, s, len(m.Progress), goals, covered); err != nil {
				return err
			}
			if opts.Report != nil {
				return opts.Report(s)
			}
			return nil
		}
	}
	if report != nil {
		next := report
		report = func(s Stats) error {
			s.TableBytes = memo.bytes
			return next(s)
		}
	}
	r, err := explore(m, opts.Key, memo, opts.Every, report, start, covered)
	r.TableBytes = memo.bytes
	return r, err
}

// Mixing is bijective. The low byte selects a shard, so a slot only needs
// the upper 56 bits. The remaining byte stores response bits plus one, with
// zero reserved for empty slots. No two keys share an encoding.
func mix(x uint64) uint64 {
	x ^= x >> 30
	x *= 0xbf58476d1ce4e5b9
	x ^= x >> 27
	x *= 0x94d049bb133111eb
	return x ^ (x >> 31)
}

type packed struct {
	shards [256]shard
	bytes  int64
}

type shard struct {
	slots []uint64
	count int
}

func (s *shard) find(key uint64) int {
	mask := len(s.slots) - 1
	i := int(key>>8) & mask
	for step := 1; ; step++ {
		v := s.slots[i]
		if v == 0 || v&^255 == key {
			return i
		}
		i = (i + step) & mask
	}
}

func (s *shard) grow() int64 {
	old := s.slots
	s.slots = make([]uint64, max(8, 2*len(old)))
	for _, v := range old {
		if v != 0 {
			s.slots[s.find(v&^255)] = v
		}
	}
	return int64(len(s.slots)-len(old)) * 8
}

func (p *packed) get(k uint64) (uint8, bool) {
	x := mix(k)
	s := &p.shards[byte(x)]
	if len(s.slots) == 0 {
		return 0, false
	}
	v := s.slots[s.find(x&^255)]
	return uint8(v) - 1, v != 0
}

func (p *packed) set(k uint64, bits uint8) { p.put(k, bits, true) }

// claim records a visit on a miss, probing a fresh key just once.
func (p *packed) claim(k uint64, visiting uint8) (uint8, bool) { return p.put(k, visiting, false) }

func (p *packed) put(k uint64, bits uint8, replace bool) (uint8, bool) {
	x := mix(k)
	s := &p.shards[byte(x)]
	if len(s.slots) == 0 {
		p.bytes += s.grow()
	}
	key := x &^ 255
	i := s.find(key)
	if prior := s.slots[i]; prior != 0 {
		if replace {
			s.slots[i] = key | uint64(bits+1)
		}
		return uint8(prior) - 1, true
	}
	if (s.count+1)*5 > len(s.slots)*4 {
		p.bytes += s.grow()
		i = s.find(key)
	}
	s.count++
	s.slots[i] = key | uint64(bits+1)
	return 0, false
}

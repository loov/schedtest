package protocol

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/gob"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
)

// Checkpoint saves completed subgraphs at each reporting interval. A later
// run reloads them and revisits the unfinished prefix. ID must identify the
// model, configuration, checks and key encoding. Supply both callbacks if
// assigning keys depends on encounter order. Use a private file per search.
type Checkpoint struct {
	File, ID string
	SaveKeys func() ([]byte, error)
	LoadKeys func([]byte) error
}

type header struct {
	Version   int
	ID        string
	Responses int
	Completed Stats
	Keys      []byte
	Goals     []string
	Covered   map[string][]Step
}

func (c Checkpoint) save(p *packed, stats Stats, n int, goals []string, covered map[string][]Step) error {
	h := header{Version: 1, ID: c.ID, Responses: n, Completed: stats, Goals: goals, Covered: covered}
	if c.SaveKeys != nil {
		keys, err := c.SaveKeys()
		if err != nil {
			return err
		}
		h.Keys = keys
	}
	f, err := os.CreateTemp(filepath.Dir(c.File), ".protocol-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	digest := sha256.New()
	w := bufio.NewWriterSize(io.MultiWriter(f, digest), 1<<16)
	enc := gob.NewEncoder(w)
	if err := enc.Encode(h); err != nil {
		return err
	}
	var entries []uint64
	for _, s := range p.shards {
		entries = entries[:0]
		for _, v := range s.slots {
			// Ancestors still on the recursion stack are not complete.
			if v != 0 && byte(v)-1 != 1<<n {
				entries = append(entries, v)
			}
		}
		if err := enc.Encode(entries); err != nil {
			return err
		}
	}
	if err := w.Flush(); err != nil {
		return err
	}
	if _, err := f.Write(digest.Sum(nil)); err != nil {
		return err
	}
	// Without a sync, a crash after the rename can leave a truncated file
	// that fails its checksum and blocks every later run.
	if err := f.Sync(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(f.Name(), c.File); err != nil {
		return err
	}
	// Persist the rename. Some platforms cannot sync a directory, so
	// ignore that error; the file contents are already durable.
	if dir, err := os.Open(filepath.Dir(c.File)); err == nil {
		dir.Sync()
		dir.Close()
	}
	return nil
}

func (c Checkpoint) load(p *packed, n, limit int, goals []string, covered map[string][]Step) (Stats, error) {
	var zero Stats
	f, err := os.Open(c.File)
	if errors.Is(err, os.ErrNotExist) {
		return zero, nil
	}
	if err != nil {
		return zero, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return zero, err
	}
	digest := sha256.New()
	size := info.Size() - sha256.Size
	if size <= 0 {
		return zero, fmt.Errorf("protocol: incomplete checkpoint")
	}
	if _, err := io.CopyN(digest, f, size); err != nil {
		return zero, err
	}
	var sum [sha256.Size]byte
	if _, err := io.ReadFull(f, sum[:]); err != nil {
		return zero, err
	}
	if !bytes.Equal(sum[:], digest.Sum(nil)) {
		return zero, fmt.Errorf("protocol: checkpoint checksum mismatch")
	}
	dec := gob.NewDecoder(io.NewSectionReader(f, 0, size))
	var h header
	if err := dec.Decode(&h); err != nil {
		return zero, err
	}
	if h.Version != 1 || h.ID != c.ID || h.Responses != n || !slices.Equal(h.Goals, goals) {
		return zero, fmt.Errorf("protocol: incompatible checkpoint")
	}
	if limit > 0 && h.Completed.States > limit {
		return zero, fmt.Errorf("protocol: checkpoint exceeds state limit")
	}
	// Entries do not store their shard byte, the stream position implies
	// it. The checksum is the only guard against misplaced entries.
	var entries []uint64
	count := 0
	for i := range p.shards {
		if err := dec.Decode(&entries); err != nil {
			return zero, err
		}
		s := &p.shards[i]
		if len(entries) == 0 {
			continue
		}
		// Restoration starts with empty shards. Allocate only the last
		// size that successive doublings would have reached.
		size := 8
		for size*4 < len(entries)*5 {
			size *= 2
		}
		s.slots = make([]uint64, size)
		p.bytes += int64(size) * 8
		for _, v := range entries {
			j := s.find(v &^ 255)
			if byte(v) == 0 || int(byte(v)) > 1<<n || s.slots[j] != 0 {
				return zero, fmt.Errorf("protocol: invalid checkpoint entry")
			}
			s.slots[j] = v
			s.count++
		}
		count += s.count
	}
	if count != h.Completed.States {
		return zero, fmt.Errorf("protocol: inconsistent checkpoint count")
	}
	if c.LoadKeys != nil {
		if err := c.LoadKeys(h.Keys); err != nil {
			return zero, err
		}
	} else if len(h.Keys) != 0 {
		return zero, fmt.Errorf("protocol: missing key decoder")
	}
	known := make(map[string]bool, len(goals))
	for _, name := range goals {
		known[name] = true
	}
	for name, path := range h.Covered {
		if !known[name] {
			return zero, fmt.Errorf("protocol: unknown coverage goal %q", name)
		}
		covered[name] = path
	}
	return h.Completed, nil
}

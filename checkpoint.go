package schedtest

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/gob"
	"fmt"
	"strconv"
	"sync/atomic"
)

// checkpointVersion changes when saved data or the order of choices does. A
// resumed search has to continue in the order it started with.
const checkpointVersion = 5

// checkpointHeader starts the saved bytes, and a SHA-256 sum of everything
// before it ends them. Versions before 5 had neither.
const checkpointHeader = "schedtest checkpoint\n"

// Compiled machine numbers start over in each process.
var checkpointProcess = rand.Text()

// Checkpoint saves an unfinished serial search. Use an ID that identifies
// the model, checks and configuration. To continue, reuse the checkpoint
// with a fresh time or path budget. Only one search may use it at a time;
// a second concurrent search, MarshalBinary or UnmarshalBinary returns an
// error. Pass it by pointer; go vet reports copies.
//
// A checkpoint of a handwritten Machine can be saved with MarshalBinary
// and resumed in another process. A checkpoint of a
// compiled scenario resumes only with the same machine in the process
// that saved it, because its visited states use that machine's IDs.
//
// Each search reports Runs and Steps for its own chunk, but Stats.States
// counts every state visited since the checkpoint started.
type Checkpoint struct {
	ID   string
	data frontier
	busy atomic.Bool
	done atomic.Bool // published at the last release
}

// frontier holds the serialized search stack, visited states and choice counts
// between chunks.
type frontier struct {
	Failed         bool
	Version        int
	ID, Config     string
	Machine        uint64
	Process        string
	Completed, Cut bool
	OverBudget     bool // traversal finished but storage prevented final checks
	Frames         []cursor
	Seen           map[string]int
	Hits           map[Choice]int
	Goals          []string
	Covered        []Witness
}

// cursor records the next actor and variant to try at one depth.
type cursor struct {
	Choices       []branch
	Pick, Variant int
}

// branch keeps a choice and the number of variants it offered on first visit.
type branch struct {
	Choice Choice
	Count  int
}

// Done reports whether every path within the configured bounds was tried.
// It can be called during a search and changes when the search returns.
func (c *Checkpoint) Done() bool { return c.done.Load() }

// MarshalBinary serializes the DFS stack and exact visited keys. Only
// use checkpoints from a trusted source with the same model version. The
// checksum in the data finds damage, not a deliberate change.
func (c *Checkpoint) MarshalBinary() ([]byte, error) {
	if err := c.claim(); err != nil {
		return nil, err
	}
	defer c.release()
	if c.data.Failed {
		return nil, fmt.Errorf("schedtest: failed checkpoint cannot be saved")
	}
	var buf bytes.Buffer
	data := c.data
	if data.Version == 0 {
		data.ID = c.ID
	}
	buf.WriteString(checkpointHeader)
	if err := gob.NewEncoder(&buf).Encode(data); err != nil {
		return nil, err
	}
	sum := sha256.Sum256(buf.Bytes())
	return append(buf.Bytes(), sum[:]...), nil
}

// UnmarshalBinary restores a checkpoint into a handle with the same ID. It
// returns an error for damaged data and for data of another version, and
// then leaves the handle as it was.
func (c *Checkpoint) UnmarshalBinary(b []byte) error {
	if err := c.claim(); err != nil {
		return err
	}
	defer c.release()
	if !bytes.HasPrefix(b, []byte(checkpointHeader)) {
		return fmt.Errorf("schedtest: incompatible checkpoint: the data has no checkpoint header, an older version may have saved it")
	}
	// Damaged keys or frames could decode and resume to a complete result
	// that skipped states.
	end := len(b) - sha256.Size
	if end < len(checkpointHeader) || sha256.Sum256(b[:end]) != [sha256.Size]byte(b[end:]) {
		return fmt.Errorf("schedtest: checkpoint checksum mismatch, the data is damaged or incomplete")
	}
	var d frontier
	if err := gob.NewDecoder(bytes.NewReader(b[len(checkpointHeader):end])).Decode(&d); err != nil {
		return err
	}
	if d.Version == 0 && d.ID != "" && d.ID == c.ID {
		// Saved before its first search.
		c.data = frontier{}
		return nil
	}
	if d.Version != checkpointVersion || c.ID == "" || d.ID != c.ID || d.Hits == nil || d.Seen == nil {
		return fmt.Errorf("schedtest: incompatible checkpoint")
	}
	for i, f := range d.Frames {
		if !f.valid() {
			return fmt.Errorf("schedtest: invalid checkpoint: step %d is outside the choices saved for it", i+1)
		}
	}
	c.data = d
	return nil
}

// valid reports whether a saved cursor points at one of its choices. A search
// that stops leaves no other kind.
func (f *cursor) valid() bool {
	for _, a := range f.Choices {
		c := a.Choice
		clock := c.Actor == -1 && c.Delay > 0 && c.Variant == 0 && a.Count == 1
		if actor := c.Actor >= 0 && c.Delay == 0 && c.Variant >= 0 && a.Count > 0; !actor && !clock {
			return false
		}
	}
	return 0 <= f.Pick && f.Pick < len(f.Choices) && 0 <= f.Variant && f.Variant < f.Choices[f.Pick].Count
}

func (c *Checkpoint) validateID() error {
	if c != nil && c.ID == "" {
		return fmt.Errorf("schedtest: checkpoint requires a model ID")
	}
	return nil
}

// claim takes the checkpoint for one search or serialization.
func (c *Checkpoint) claim() error {
	if err := c.validateID(); err != nil {
		return err
	}
	if !c.busy.CompareAndSwap(false, true) {
		return fmt.Errorf("schedtest: checkpoint %q is in use by another search", c.ID)
	}
	return nil
}

// release publishes the result for Done and ends the claim.
func (c *Checkpoint) release() {
	c.done.Store(c.data.Completed && !c.data.Failed && !c.data.OverBudget)
	c.busy.Store(false)
}

// campaign pairs a traversal with its checkpoint. It stores keys as owned
// bytes so padding, addresses and hash seeds cannot affect a resumed search.
type campaign[S comparable] struct {
	*traversal[S]
	*frontier
	scratch State
	offers  []alternative
}

// key encodes the snapshot and, for bounded searches, the last actor that ran.
func (c *campaign[S]) key(s *S, last int) []byte {
	c.scratch.reset()
	if c.opts.PreemptionBound != nil {
		c.scratch.Int(last)
	}
	c.scratch.Add("", s)
	return c.scratch.buf
}

// openCheckpoint claims the search's checkpoint and checks that this search
// can resume it. It runs before the traversal so misuse is reported as an
// error, not as a model failure.
func (x *traversal[S]) openCheckpoint() (_ *Checkpoint, err error) {
	cp := x.opts.Checkpoint
	if cp == nil {
		cp = &Checkpoint{ID: "temporary"}
	}
	if err := cp.claim(); err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			cp.release()
		}
	}()
	defer catchPanic(&err)
	c := campaign[S]{traversal: x, frontier: &cp.data}
	config := fmt.Sprintf("%T/%d/%s", x.machine.Initial, x.machine.Actors, x.opts.saved()) + string(c.key(&x.machine.Initial, -1))
	if c.Version == 0 {
		cp.data = frontier{Version: checkpointVersion, ID: cp.ID, Config: config, Machine: x.machine.instance, Hits: map[Choice]int{}, Seen: make(map[string]int, x.opts.ExpectedStates)}
		for _, g := range x.machine.goals {
			cp.data.Goals = append(cp.data.Goals, g.name)
		}
		if c.Machine != 0 {
			c.Process = checkpointProcess
		}
	} else if c.Config != config || c.ID != cp.ID {
		return nil, fmt.Errorf("schedtest: checkpoint configuration changed")
	} else if c.Machine != x.machine.instance || c.Machine != 0 && c.Process != checkpointProcess {
		// Compiled scenarios key visited states by IDs that only the
		// saving machine can interpret.
		return nil, fmt.Errorf("schedtest: checkpoint belongs to another compiled machine; resume with the machine that saved it")
	}
	if c.Failed {
		return nil, fmt.Errorf("schedtest: cannot resume a failed checkpoint")
	}
	return cp, nil
}

// budget continues a serial search from a checkpoint claimed by
// openCheckpoint. Explore releases it after writing back coverage. A failed
// traversal leaves the checkpoint unusable.
func (x *traversal[S]) budget(cp *Checkpoint) (err error) {
	defer catchPanic(&err)
	c := campaign[S]{traversal: x, frontier: &cp.data}
	defer func() { x.stats.States = len(c.Seen) }()
	if !c.Completed {
		// A panic can leave a branch half explored. Allow
		// resumption only after the visit returns. The storage limit
		// stops before the step's state is recorded, like a budget.
		c.Failed = true
		c.Completed, err = c.visitBudget(x.machine.Initial, -1, 0, 0)
		err = sound(err)
		c.Failed = err != nil && (x.storage == nil || !x.storage.full)
	}
	x.stats.Complete = c.Completed && !c.Cut && err == nil
	x.stats.BoundComplete = x.opts.PreemptionBound != nil && c.Completed && err == nil
	return err
}

// coverageKey distinguishes identical labels at different source sites without
// changing the saved choice.
func (c *campaign[S]) coverageKey(state S, choice Choice) Choice {
	if choice.Actor >= 0 && c.machine.Site != nil {
		c.callback = reductionCallback
		choice.Label = strconv.Itoa(len(choice.Label)) + ":" + choice.Label + c.machine.Site(state, choice.Actor)
		c.callback = noCallback
	}
	return choice
}

// visitBudget replays the saved prefix without charging for it and explores
// new branches until the budget runs out. key folds the path for the seeded
// shuffle, see mixChoice.
func (c *campaign[S]) visitBudget(state S, last, used int, key uint64) (bool, error) {
	depth := len(c.path)
	offered, err := c.machine.expand(c.offers[:0], &state)
	if err != nil {
		return false, err
	}
	c.offers = offered
	if len(offered) == 0 {
		c.finish()
		return true, nil
	}
	canSwitch := preemptible(offered, last)
	if depth == len(c.Frames) {
		offered = c.opts.variants(offered)
		hits := c.Hits
		if c.opts.Coverage && c.machine.Site != nil && len(offered) > 1 {
			hits = make(map[Choice]int, len(offered))
			for _, a := range offered {
				hits[a.choice] = c.Hits[c.coverageKey(state, a.choice)]
			}
		}
		c.opts.order(offered, key, hits)
		// Once the parent has copied its offers we can reuse the scratch
		// space in the child. Keep each cursor's own choices for replay.
		if depth == cap(c.Frames) {
			c.Frames = append(c.Frames, cursor{})
		} else {
			c.Frames = c.Frames[:depth+1]
		}
		f := &c.Frames[depth]
		*f = cursor{Choices: f.Choices[:0]}
		for _, a := range offered {
			f.Choices = append(f.Choices, branch{a.choice, a.count})
		}
	}
	f := &c.Frames[depth]
	for f.Pick < len(f.Choices) {
		a := f.Choices[f.Pick]
		choice := a.Choice
		choice.Variant += f.Variant
		// Without a bound every visit costs the same. The key then omits
		// the last actor, so a cheaper visit would reopen a known state.
		cost := used
		if c.opts.PreemptionBound != nil && canSwitch && choice.Actor != last {
			cost++
		}
		resume := depth+1 < len(c.Frames)
		if c.opts.PreemptionBound != nil && cost > *c.opts.PreemptionBound {
			c.Cut = true
			f.Pick++
			f.Variant = 0
			continue
		}
		// Save the cursor before checking budgets. A restored prefix
		// was already charged under the same depth limit.
		if resume {
			if c.exhausted() {
				return false, nil
			}
			c.path = append(c.path, choice)
		} else if ok, err := c.beginStep(choice); !ok {
			return false, err
		}
		next := c.machine.Resume(state, choice)
		known := false
		if resume {
			// Restoring the prefix skips checkStep, but rebuilding
			// the snapshots can still allocate.
			if err := c.storage.check(); err != nil {
				return false, err
			}
		} else {
			if err := c.machine.checkStep(state, choice, next); err != nil {
				return false, err
			}
			if c.opts.Coverage {
				// Count every variant of a wide entry under the
				// entry that order reads. A step that MaxBytes
				// stopped runs again after resuming, so it counts then.
				c.Hits[c.coverageKey(state, a.Choice)]++
			}
			key := c.key(&next, choice.Actor)
			// The scratch bytes are valid until the next key. Only
			// the cheapest visit needs an owned copy.
			if best, ok := c.Seen[string(key)]; ok && best <= cost {
				known = !c.opts.Exhaustive
			} else {
				c.Seen[string(key)] = cost
			}
		}
		if known {
			c.finish()
		} else if ok, err := c.visitBudget(next, choice.Actor, cost, mixChoice(key, choice)); !ok || err != nil {
			return false, err
		}
		c.path = c.path[:depth]
		f = &c.Frames[depth]
		f.Variant++
		if f.Variant == a.Count {
			f.Pick++
			f.Variant = 0
		}
	}
	c.Frames = c.Frames[:depth]
	return true, nil
}

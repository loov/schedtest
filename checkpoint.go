package schedtest

import (
	"bytes"
	"crypto/rand"
	"encoding/gob"
	"fmt"
)

// Interpreted machine numbers start over in each process.
var checkpointProcess = rand.Text()

// Checkpoint saves an unfinished serial search. Use an ID that identifies
// the model, checks and configuration. To continue, reuse the checkpoint
// with a fresh time or path budget. Only one search may use it at a time.
type Checkpoint struct {
	ID   string
	data frontier
}

type frontier struct {
	Failed         bool
	Version        int
	ID, Config     string
	Machine        uint64
	Process        string
	Completed, Cut bool
	Frames         []cursor
	Seen           map[string]int
	Hits           map[Choice]int
}

type cursor struct {
	Choices       []branch
	Pick, Variant int
}

type branch struct {
	Choice Choice
	Count  int
}

// Done reports whether every path within the configured bounds was tried.
func (c *Checkpoint) Done() bool { return c.data.Completed }

// MarshalBinary serializes the DFS stack and exact visited keys. Only
// use checkpoints from a trusted source with the same model version.
func (c *Checkpoint) MarshalBinary() ([]byte, error) {
	if c.data.Failed {
		return nil, fmt.Errorf("schedtest: failed checkpoint cannot be saved")
	}
	var buf bytes.Buffer
	err := gob.NewEncoder(&buf).Encode(c.data)
	return buf.Bytes(), err
}

// UnmarshalBinary restores a checkpoint into a handle with the same ID.
func (c *Checkpoint) UnmarshalBinary(b []byte) error {
	var d frontier
	if err := gob.NewDecoder(bytes.NewReader(b)).Decode(&d); err != nil {
		return err
	}
	if d.Version != 2 || c.ID == "" || d.ID != c.ID || d.Hits == nil || d.Seen == nil {
		return fmt.Errorf("schedtest: incompatible checkpoint")
	}
	c.data = d
	return nil
}

// Store value keys as owned bytes to include unexported fields without
// depending on address identity, random hash seeds or Go struct padding.
type campaign[S comparable] struct {
	*traversal[S]
	*frontier
	scratch State
}

func (c *campaign[S]) key(s *S, last int) string {
	c.scratch.reset()
	if c.opts.PreemptionBound != nil {
		c.scratch.Int(last)
	}
	c.scratch.Add("", s)
	return string(c.scratch.buf)
}

func (x *traversal[S]) budget() (err error) {
	defer catchPanic(&err)
	cp := x.opts.Checkpoint
	if cp == nil {
		cp = &Checkpoint{ID: "temporary"}
	} else if cp.ID == "" {
		return fmt.Errorf("schedtest: checkpoint requires a model ID")
	}
	c := campaign[S]{traversal: x, frontier: &cp.data}
	limit := -1
	if x.opts.PreemptionBound != nil {
		limit = *x.opts.PreemptionBound
	}
	config := fmt.Sprintf("%T/%d/%d/%d/%t/%t/%d/", x.machine.Initial, x.machine.Actors, x.opts.MaxSteps, x.opts.Seed, x.opts.Coverage, x.opts.Exhaustive, limit) + c.key(&x.machine.Initial, -1)
	if c.Version == 0 {
		cp.data = frontier{Version: 2, ID: cp.ID, Config: config, Machine: x.machine.instance, Hits: map[Choice]int{}, Seen: make(map[string]int, x.opts.ExpectedStates)}
		if c.Machine != 0 {
			c.Process = checkpointProcess
		}
	} else if c.Config != config || c.ID != cp.ID {
		return fmt.Errorf("schedtest: checkpoint configuration changed")
	} else if c.Machine != x.machine.instance || c.Machine != 0 && c.Process != checkpointProcess {
		// Interpreted scenarios key visited states by IDs that only the
		// saving machine can interpret.
		return fmt.Errorf("schedtest: checkpoint belongs to another compiled machine; resume with the machine that saved it")
	}
	if c.Failed {
		return fmt.Errorf("schedtest: cannot resume a failed checkpoint")
	}
	if !c.Completed {
		// A panic can leave a branch half explored. Allow
		// resumption only after the visit returns.
		c.Failed = true
		c.Completed, err = c.visitBudget(x.machine.Initial, -1, 0)
		c.Failed = err != nil
	}
	x.stats.Complete = c.Completed && !c.Cut && err == nil
	x.stats.States = len(c.Seen)
	return err
}

// Separate repeated labels such as "lock" at different call sites.
// Keep the original label in the schedule and the checkpoint cursor.
func (c *campaign[S]) coverageKey(state S, choice Choice) Choice {
	if choice.Actor >= 0 && c.machine.Site != nil {
		choice.Label += "\x00" + c.machine.Site(state, choice.Actor)
	}
	return choice
}

func (c *campaign[S]) visitBudget(state S, last, used int) (bool, error) {
	depth := len(c.path)
	offered := c.machine.offers(state)
	if len(offered) == 0 {
		if c.machine.Terminal != nil {
			if err := c.machine.Terminal(state); err != nil {
				return false, err
			}
		}
		c.finish()
		return true, nil
	}
	if depth >= c.opts.MaxSteps {
		return false, fmt.Errorf("path longer than %d steps", c.opts.MaxSteps)
	}
	canSwitch := preemptible(offered, last)
	if depth == len(c.Frames) {
		hits := c.Hits
		if c.opts.Coverage && c.machine.Site != nil && len(offered) > 1 {
			hits = make(map[Choice]int, len(offered))
			for _, a := range offered {
				hits[a.choice] = c.Hits[c.coverageKey(state, a.choice)]
			}
		}
		c.opts.order(offered, depth, hits)
		f := cursor{}
		for _, a := range offered {
			f.Choices = append(f.Choices, branch{a.choice, a.count})
		}
		c.Frames = append(c.Frames, f)
	}
	f := &c.Frames[depth]
	for f.Pick < len(f.Choices) {
		a := f.Choices[f.Pick]
		choice := a.Choice
		choice.Variant = f.Variant
		cost := used
		if canSwitch && choice.Actor != last {
			cost++
		}
		resume := depth+1 < len(c.Frames)
		if c.opts.PreemptionBound != nil && cost > *c.opts.PreemptionBound {
			c.Cut = true
			f.Pick++
			f.Variant = 0
			continue
		}
		if !resume && c.exhausted() {
			return false, nil
		}
		c.path = append(c.path, choice)
		next := c.machine.Resume(state, choice)
		known := false
		if !resume {
			c.stats.Steps++
			if c.opts.Coverage {
				c.Hits[c.coverageKey(state, a.Choice)]++
			}
			if check := c.machine.Check; check != nil {
				if err := check(next); err != nil {
					return false, err
				}
			}
			key := c.key(&next, choice.Actor)
			known = dominated(c.Seen, key, cost) && !c.opts.Exhaustive
		}
		if known {
			c.finish()
		} else if ok, err := c.visitBudget(next, choice.Actor, cost); !ok || err != nil {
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

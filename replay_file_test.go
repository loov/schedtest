package schedtest

import (
	"flag"
	"path/filepath"
	"testing"

	"github.com/loov/schedtest/internal/command"
)

// A recorded schedule can be a valid prefix for the wrong machine.
// Refuse it before offering steps. Explicit schedules and Resolve do
// not consume the file and remain available to the test.
func TestReplayScheduling(t *testing.T) {
	prev, path := replayFile, *replayFlag
	t.Cleanup(func() { replayFile, *replayFlag = prev, path })
	replayFile = &command.Record{Version: 2, Scheduling: command.SharedMemory, Schedule: "0"}
	*replayFlag = replayFile.Schedule
	steps := 0
	m := Machine[ModelState]{
		model: &modelExecution{compiledProgram: new(compiledProgram), entryLabels: []string{"worker"}}, Actors: 1,
		Offer: func(s ModelState, id int) (string, int) {
			if s == 0 {
				return "worker", 1
			}
			return "", 0
		},
		Resume: func(s ModelState, c Choice) ModelState { steps++; return 1 },
	}
	var script Script
	script.Run("worker")
	if _, err := m.Explore(Options{}); err == nil {
		t.Error("wrong scheduling accepted by search")
	}
	if _, err := script.execute(m, true); err == nil {
		t.Error("wrong scheduling accepted by script")
	}
	if _, err := Explore(t, func(s *Scenario) { t.Error("ran native setup") }, Options{}); err == nil {
		t.Error("wrong scheduling accepted by native search")
	}
	if steps != 0 {
		t.Fatal("ran steps", steps)
	}
	if _, err := m.Explore(Options{Schedule: "0"}); err != nil {
		t.Fatal(err)
	}
	if _, err := script.Resolve(m); err != nil {
		t.Fatal(err)
	}
	m.model.sharedMemory = true
	if st, err := m.Explore(Options{}); err != nil || !st.Replayed {
		t.Fatal(st, err)
	}
	if _, err := script.execute(m, true); err != nil {
		t.Fatal(err)
	}
	if err := command.SearchFresh(func() error {
		m.model.sharedMemory = false
		st, err := m.Explore(Options{})
		if st.Replayed {
			t.Error("replay inside fresh search")
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func TestReplayFlagOrder(t *testing.T) {
	prev, path := replayFile, *replayFlag
	t.Cleanup(func() { replayFile, *replayFlag = prev, path })
	file := filepath.Join(t.TempDir(), "saved.json")
	if err := (command.Record{Version: 2, Scheduling: command.SharedMemory, Schedule: "0"}).Save(file); err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{"1", "0", ""} {
		if err := flag.Set("schedtest.replay-file", file); err != nil {
			t.Fatal(err)
		}
		if replayFile == nil || flagSchedule() != "0" || flag.Lookup("schedtest.replay").Value.String() != "0" {
			t.Fatalf("missing file replay %v %q", replayFile, flagSchedule())
		}
		if err := flag.Set("schedtest.replay", raw); err != nil {
			t.Fatal(err)
		}
		if replayFile != nil || flagSchedule() != raw {
			t.Errorf("raw replay %q left %v and %q", raw, replayFile, flagSchedule())
		}
	}
}

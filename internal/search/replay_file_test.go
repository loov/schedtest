package search

import (
	"flag"
	"path/filepath"
	"testing"

	"github.com/loov/schedtest/internal/command"
)

func TestReplayFlagOrder(t *testing.T) {
	prev, path := ReplayFile, *ReplayFlag
	t.Cleanup(func() { ReplayFile, *ReplayFlag = prev, path })
	file := filepath.Join(t.TempDir(), "saved.json")
	if err := (command.Record{Scheduling: command.SharedMemory, Schedule: "0"}).Save(file); err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{"1", "0", ""} {
		if err := flag.Set("schedtest.replay-file", file); err != nil {
			t.Fatal(err)
		}
		if ReplayFile == nil || flagSchedule() != "0" || flag.Lookup("schedtest.replay").Value.String() != "0" {
			t.Fatalf("missing file replay %v %q", ReplayFile, flagSchedule())
		}
		if err := flag.Set("schedtest.replay", raw); err != nil {
			t.Fatal(err)
		}
		if ReplayFile != nil || flagSchedule() != raw {
			t.Errorf("raw replay %q left %v and %q", raw, ReplayFile, flagSchedule())
		}
	}
}

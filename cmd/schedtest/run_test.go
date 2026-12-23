package main

import (
	"testing"

	"github.com/loov/schedtest/internal/command"
)

func TestSameFailureDifferentSchedule(t *testing.T) {
	replay := command.Record{Test: "TestA", Package: "p", Cause: "failure", Schedule: "0,1"}
	record := replay
	record.Schedule = "0"
	if err := finish([]command.Record{record}, &replay, "", nil, false); exitCode(err) != statusNotReproduced {
		t.Fatal(err)
	}
	record.Requested = replay.Schedule
	if err := finish([]command.Record{record}, &replay, "", nil, false); err != nil {
		t.Fatal(err)
	}
}

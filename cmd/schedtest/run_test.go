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

func TestCauseCollision(t *testing.T) {
	f := command.Record{Package: "p", Test: "TestA", Schedule: "0", Cause: "schedtest.Violation boom", OldCause: "schedtest.Violation invariant failed at boom"}
	other := f
	other.Cause, other.OldCause = f.OldCause, ""
	t.Chdir(t.TempDir())
	if err := other.Save("failure.json"); err != nil {
		t.Fatal(err)
	}
	saved, err := command.Load("failure.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := finish([]command.Record{f}, &saved, "", nil, false); exitCode(err) != statusNotReproduced {
		t.Fatalf("matched a different violation: %v", err)
	}
	if err := finish([]command.Record{f}, &other, "", nil, false); err != nil {
		t.Fatalf("legacy cause: %v", err)
	}
}

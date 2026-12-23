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

func TestReplayBenchmark(t *testing.T) {
	module(t, "bench", map[string]string{
		"bench_test.go": `package bench
import ("testing";"github.com/loov/schedtest")
func TestOther(t *testing.T){ t.Fatal("unexpected test") }
func BenchmarkX(b *testing.B){
 b.Run("case.1",func(b *testing.B){
  schedtest.Check(b,func(s *schedtest.Scenario){s.Go("boom",func(a *schedtest.Actor){a.Fatal("broken")})},schedtest.Options{})
 })
}`,
	})
	if err := run([]string{"explore", "-run=^$", ".", "--", "-bench=BenchmarkX"}); exitCode(err) != 1 {
		t.Fatal(err)
	}
	saved := load(t, "failure.json")
	if saved.Test != "BenchmarkX/case.1" {
		t.Fatal(saved)
	}
	t.Setenv("GOFLAGS", "-mod=mod -bench=Other")
	for _, mode := range []string{"replay", "minimize"} {
		if err := run([]string{mode, "-out", mode + ".json", "failure.json"}); exitCode(err) != 1 {
			t.Fatalf("%s: %v", mode, err)
		}
		if got := load(t, mode+".json"); got.Test != saved.Test {
			t.Fatal(got)
		}
		if err := run([]string{mode, "failure.json", "--", "-args", "-test.bench=Other"}); exitCode(err) != 2 {
			t.Fatalf("%s accepted a second benchmark filter: %v", mode, err)
		}
	}
}

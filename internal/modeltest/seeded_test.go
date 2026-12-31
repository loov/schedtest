package modeltest

import (
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/loov/schedtest"
	"github.com/loov/schedtest/native"
)

// TestSeededCheckpoint compares the entire search order across restores.
// Each seed leaves at least one successful path before the lost update.
func TestSeededCheckpoint(t *testing.T) {
	m, err := schedtest.Compile(stepLostUpdate)
	if err != nil {
		t.Fatal(err)
	}
	for _, seed := range []int64{7, 43, -1} {
		for _, coverage := range []bool{false, true} {
			t.Run(fmt.Sprintf("seed=%d/coverage=%t", seed, coverage), func(t *testing.T) {
				lost := func(err error) string {
					t.Helper()
					f, ok := errors.AsType[*schedtest.Failure](err)
					_, violated := errors.AsType[schedtest.Violation](err)
					if !ok || !violated {
						t.Fatalf("want lost update, got %v", err)
					}
					return schedtest.Schedule(f.Path)
				}
				var paths []string
				opts := schedtest.Options{Exhaustive: true, Seed: seed, Coverage: coverage, Trace: func(p []schedtest.Choice) {
					paths = append(paths, schedtest.Schedule(p))
				}}
				_, err := m.Explore(opts)
				want := lost(err)
				if len(paths) < 2 || paths[len(paths)-1] != want {
					t.Fatalf("want a successful path before %s, got %v", want, paths)
				}
				full := paths
				paths = nil
				opts.Checkpoint = &schedtest.Checkpoint{ID: "lost:v1"}
				opts.MaxRuns = 1
				for i := range full {
					_, err = m.Explore(opts)
					if err != nil || opts.Checkpoint.Done() {
						break
					}
					data, marshalErr := opts.Checkpoint.MarshalBinary()
					if marshalErr != nil {
						t.Fatal(marshalErr)
					}
					opts.Checkpoint = &schedtest.Checkpoint{ID: "lost:v1"}
					if err := opts.Checkpoint.UnmarshalBinary(data); err != nil {
						t.Fatalf("restore after path %d: %v", i+1, err)
					}
				}
				if got := lost(err); got != want || !slices.Equal(paths, full) {
					t.Fatalf("resumed paths %v, failure %s, want %v, failure %s", paths, got, full, want)
				}
				// Group labels differ between runners. Replay numeric choices.
				replay := schedtest.Options{Schedule: want}
				_, err = native.Explore(t, stepLostUpdate, replay)
				if got := lost(err); got != want {
					t.Fatalf("native replay %s, want %s", got, want)
				}
			})
		}
	}
}

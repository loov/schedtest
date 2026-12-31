package boundary

import (
	"os"
	"testing"

	"github.com/loov/schedtest"
)

func BenchmarkCounter(b *testing.B) {
	schedtest.RunBenchmark(b, func(b *testing.B) {
		m, err := schedtest.Compile(count)
		if err != nil {
			b.Fatal(err)
		}
		b.ReportAllocs()
		for b.Loop() {
			if stats, err := m.Explore(schedtest.Options{}); err != nil || !stats.Complete {
				b.Fatal(stats, err)
			}
		}
		b.ReportMetric(7, "checks/op")
	})
}

func BenchmarkRows(b *testing.B) {
	schedtest.RunBenchmark(b, func(b *testing.B) {
		for _, name := range []string{"left", "right", "excluded"} {
			b.Run(name, func(b *testing.B) {
				if os.Getenv("BOUNDARY_SELECT") != "" && (name != "left" || !testing.Short() || !*enabled) {
					b.Fatal("unexpected selection", b.Name())
				}
				m, err := schedtest.Compile(func(s *schedtest.Scenario) {
					s.Go("worker", func(a *schedtest.Actor) { a.Step("pause") })
				})
				if err != nil {
					b.Fatal(err)
				}
				b.ResetTimer()
				for range b.N {
					if got, err := m.Explore(schedtest.Options{}); err != nil || got.Steps != 2 {
						b.Fatal(got, err)
					}
				}
				b.ReportMetric(3, "rows/op")
			})
		}
	})
}

func BenchmarkResult(b *testing.B) {
	schedtest.RunBenchmark(b, func(b *testing.B) {
		switch os.Getenv("BOUNDARY_MASK") {
		case "cleanup":
			b.Cleanup(func() { b.Error("benchmark cleanup failed") })
		case "incomplete":
			if b.N > 1 {
				os.Exit(0)
			}
		case "skip":
			b.Skip("intentional benchmark skip")
		case "scenario":
			schedtest.Check(b, unsupported, schedtest.Options{})
		default:
			for b.Loop() {
			}
		}
	})
}

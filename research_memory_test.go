package schedtest

import (
	"strings"
	"testing"
)

func TestStudySharedMemory(t *testing.T) {
	const dir = "internal/modeltest"
	pkg := studyPackage(t, dir)
	fn := pkg.Func("lostUpdate")
	a, err := analyze(fn, ModelConfig{SharedMemory: true})
	if err != nil {
		t.Fatal(err)
	}
	src, err := emitFixed(fn, &a)
	if err != nil {
		t.Fatal(err)
	}
	compareFixedStudy(t, dir, "memory", studyWithModel(fn, src))
}

// An address can reach a helper through a parameter or an alias.
// Heap cells hidden by expansion, including a closure local and a
// captured pointer, also need gates. Reject these until we can track
// the actual address on every resume.
func TestStudySharedMemoryLimits(t *testing.T) {
	pkg := depthPackage(t, []byte(`package structcase

import st "github.com/loov/schedtest"

func memoryIncrement[T ~int](p *T){ *p++ }
func ScalarAlias(s *st.Scenario) {
	var n int
	s.Go("increment",func(a *st.Actor){
		for range 2 {
			p:=&n
			memoryIncrement(p)
		}
	})
}
func CapturedPointer(s *st.Scenario) {
	var n int
	p := &n
	s.Go("increment",func(*st.Actor){ *p++ })
}
func SharedSlice(s *st.Scenario) {
	var n int
	data:=[]int{1}
	s.Go("increment",func(*st.Actor){ n+=data[0] })
}
func LocalCapture(s *st.Scenario) {
	var n int
	s.Go("increment",func(*st.Actor){
		var local int
		inc:=func(){local++}
		inc()
		n+=local
	})
}
`))
	for _, name := range []string{"ScalarAlias", "CapturedPointer", "SharedSlice", "LocalCapture"} {
		t.Run(name, func(t *testing.T) {
			fn := pkg.Func(name)
			a, err := analyze(fn, ModelConfig{SharedMemory: true})
			if err != nil {
				t.Fatal(err)
			}
			_, err = emitFixed(fn, &a)
			if name == "ScalarAlias" {
				if err != nil {
					t.Fatal(err)
				}
			} else if err == nil || !strings.Contains(err.Error(), "depth_bench_test.go:") {
				t.Fatalf("want source diagnostic, got %v", err)
			}
		})
	}
}

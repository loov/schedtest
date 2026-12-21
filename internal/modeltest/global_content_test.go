package modeltest

import (
	"errors"
	"strings"
	"testing"

	"github.com/loov/schedtest"
)

// The maps and channels below start empty. Something other than a scenario
// fills or closes each of them.
var (
	registry      = map[string]int{}
	_             = registerName("a")
	filledChan    = make(chan int, 1)
	literalClosed = make(chan int)
	testMap       = map[string]int{}
	testDeleted   = map[string]int{}
	testPassed    = map[string]int{}
	testEscaped   = map[string]int{}
	testChan      = make(chan int, 1)
	testSelect    = make(chan int, 1)
	testClosed    = make(chan int)
	testMethod    = map[string]int{}
)

func registerName(name string) bool { registry[name] = 1; return true }

func init() { fillChan() }

func fillChan() { filledChan <- 1 }

func init() {
	_ = func() { close(literalClosed) }
}

func putName(m map[string]int) { m["x"] = 1 }

type putter interface{ put() }

type mapPutter struct{}

func (mapPutter) put() { putName(testMethod) }

// methodCount is written by a method a test calls through an interface,
// initCount by one that initialization calls.
var methodCount, initCount int

type methodSetter struct{}

func (methodSetter) put() { methodCount = 5 }

type initSetter struct{}

func (initSetter) put() { setInitCount() }

func setInitCount() { initCount = 5 }

func init() {
	var p putter = initSetter{}
	p.put()
}

// kept is read by tests and written only by scenarios. idleCount is written
// by a method that initialization converts to an interface but never calls.
var (
	kept     = map[string]int{}
	keptChan = make(chan int, 1)

	idleCount int
	idle      = any(idleSetter{})
)

type idleSetter struct{}

func (idleSetter) idle() { idleCount++ }

func hasName(m map[string]int, name string) bool { _, ok := m[name]; return ok }

// TestGlobalContent checks that the model rejects a global whose map or
// channel does not start as declared, instead of starting it empty.
func TestGlobalContent(t *testing.T) {
	testMap["x"] = 1
	delete(testDeleted, "x")
	putName(testPassed)
	escaped := []map[string]int{testEscaped}
	escaped[0]["x"] = 1
	testChan <- 1
	select {
	case testSelect <- 1:
	default:
	}
	close(testClosed)
	for _, p := range []putter{mapPutter{}, methodSetter{}} {
		p.put()
	}
	if len(registry) != 1 || len(filledChan) != 1 || methodCount != 5 || initCount != 5 {
		t.Fatal("globals not filled")
	}
	for name, setup := range map[string]func(*schedtest.Scenario){
		"registry":      func(s *schedtest.Scenario) { s.Go("", func(*schedtest.Actor) { _ = len(registry) }) },
		"filledChan":    func(s *schedtest.Scenario) { s.Go("", func(*schedtest.Actor) { _ = len(filledChan) }) },
		"literalClosed": func(s *schedtest.Scenario) { s.Go("", func(*schedtest.Actor) { _ = len(literalClosed) }) },
		"testMap":       func(s *schedtest.Scenario) { s.Go("", func(*schedtest.Actor) { _ = len(testMap) }) },
		"testDeleted":   func(s *schedtest.Scenario) { s.Go("", func(*schedtest.Actor) { _ = len(testDeleted) }) },
		"testPassed":    func(s *schedtest.Scenario) { s.Go("", func(*schedtest.Actor) { _ = len(testPassed) }) },
		"testEscaped":   func(s *schedtest.Scenario) { s.Go("", func(*schedtest.Actor) { _ = len(testEscaped) }) },
		"testChan":      func(s *schedtest.Scenario) { s.Go("", func(*schedtest.Actor) { _ = len(testChan) }) },
		"testSelect":    func(s *schedtest.Scenario) { s.Go("", func(*schedtest.Actor) { _ = len(testSelect) }) },
		"testClosed":    func(s *schedtest.Scenario) { s.Go("", func(*schedtest.Actor) { _ = len(testClosed) }) },
		"testMethod":    func(s *schedtest.Scenario) { s.Go("", func(*schedtest.Actor) { _ = len(testMethod) }) },
		"methodCount":   func(s *schedtest.Scenario) { s.Go("", func(*schedtest.Actor) { _ = methodCount }) },
		"initCount":     func(s *schedtest.Scenario) { s.Go("", func(*schedtest.Actor) { _ = initCount }) },
		// The scenario's own writes keep the global in a heap cell, which
		// has the same unknown start.
		"methodCount ": func(s *schedtest.Scenario) { s.Go("", func(*schedtest.Actor) { methodCount++ }) },
		"initCount ":   func(s *schedtest.Scenario) { s.Go("", func(*schedtest.Actor) { initCount++ }) },
	} {
		_, err := schedtest.Compile(setup)
		if err == nil || !strings.Contains(err.Error(), "unsupported mutable global github.com/loov/schedtest/internal/modeltest."+strings.TrimSpace(name)) {
			t.Errorf("%s: want a rejection, got %v", name, err)
		}
	}
}

// TestGlobalContentRead checks that reads outside a scenario do not reject
// a global.
func TestGlobalContentRead(t *testing.T) {
	if len(kept) != 0 || kept["x"] != 0 || hasName(kept, "x") || kept == nil {
		t.Fatal("kept is not empty")
	}
	for range kept {
		t.Fatal("kept is not empty")
	}
	select {
	case <-keptChan:
		t.Fatal("keptChan is not empty")
	default:
	}
	schedtest.Check(t, func(s *schedtest.Scenario) {
		s.Go("", func(a *schedtest.Actor) {
			kept["x"]++
			keptChan <- 1
			idleCount++
			if len(kept) != 1 || len(keptChan) != 1 || cap(keptChan) != 1 || idleCount != 1 {
				a.Fatal("wrong content")
			}
		})
	}, schedtest.Options{})
}

var (
	errKept   = errors.New("kept")
	errInit   = errors.New("init")
	errHelper = errors.New("helper")
	errTest   = errors.New("test")
	errMethod = errors.New("method")
	errPtr    = errors.New("pointer")
	errPtrs   = []*error{&errPtr}
)

func init() { errInit = nil }

func init() { setErr() }

func setErr() { errHelper = errKept }

type errSetter struct{}

func (errSetter) put() { errMethod = errKept }

// resetErr is dead code, so it rejects nothing.
func resetErr() { errKept = nil }

// TestGlobalSentinel checks that the model rejects an error variable that
// initialization or a test changes, unless the configuration names it as
// a sentinel.
func TestGlobalSentinel(t *testing.T) {
	errTest = errKept
	var p putter = errSetter{}
	p.put()
	*errPtrs[0] = nil
	for name, setup := range map[string]func(*schedtest.Scenario){
		"errInit":   func(s *schedtest.Scenario) { s.Go("", func(*schedtest.Actor) { _ = errInit == nil }) },
		"errHelper": func(s *schedtest.Scenario) { s.Go("", func(*schedtest.Actor) { _ = errHelper == nil }) },
		"errTest":   func(s *schedtest.Scenario) { s.Go("", func(*schedtest.Actor) { _ = errTest == nil }) },
		"errMethod": func(s *schedtest.Scenario) { s.Go("", func(*schedtest.Actor) { _ = errMethod == nil }) },
		"errPtr":    func(s *schedtest.Scenario) { s.Go("", func(*schedtest.Actor) { _ = errPtr == nil }) },
	} {
		_, err := schedtest.Compile(setup)
		if err == nil || !strings.Contains(err.Error(), "modeltest."+name+" ") || !strings.Contains(err.Error(), `list "modeltest.`+name+`" in ModelConfig.Sentinels`) {
			t.Errorf("%s: want a rejection, got %v", name, err)
		}
		cfg := schedtest.ModelConfig{Sentinels: []string{"modeltest." + name}}
		if _, err := cfg.Compile(setup); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	schedtest.Check(t, func(s *schedtest.Scenario) {
		s.Go("", func(a *schedtest.Actor) {
			if errKept == nil || errKept.Error() != "kept" {
				a.Fatal("lost the error")
			}
		})
	}, schedtest.Options{})
}

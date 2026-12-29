package modeltest

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"reflect"
	"sort"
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
		if err == nil || !strings.Contains(err.Error(), "modeltest."+name+" ") || name == "errTest" && !strings.Contains(err.Error(), "(TestGlobalSentinel can change it") || !strings.Contains(err.Error(), `list "modeltest.`+name+`" in ModelConfig.Sentinels`) {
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

// Package initialization puts the values below in interfaces, and a test
// calls their methods. Each method fills the map and the counter that
// share its name. No initialization code calls a method named store.
var (
	inVar     storer         = boxedVar{}
	inField                  = &storerField{&boxedField{}}
	inMap                    = map[string]storer{"a": &boxedGeneric[int]{}}
	inFunc                   = newStorer()
	inSorter  sort.Interface = boxedSorter{}
	inPrinter any            = boxedPrinter{}

	varMap, fieldMap, genericMap = map[string]int{}, map[string]int{}, map[string]int{}
	funcMap, sorterMap, printMap = map[string]int{}, map[string]int{}, map[string]int{}

	varCount, fieldCount, genericCount, funcCount, sorterCount, printCount int
)

type storer interface{ store() }

type (
	boxedVar            struct{}
	boxedField          struct{}
	boxedGeneric[T any] struct{ _ T }
	boxedFunc           struct{}
	boxedSorter         struct{}
	boxedPrinter        struct{}
	storerField         struct{ p storer }
)

func newStorer() storer { return boxedFunc{} }

func (boxedVar) store()             { varCount++; varMap["x"] = 1 }
func (*boxedField) store()          { fieldCount++; fieldMap["x"] = 1 }
func (*boxedGeneric[T]) store()     { genericCount++; genericMap["x"] = 1 }
func (boxedFunc) store()            { funcCount++; funcMap["x"] = 1 }
func (boxedSorter) Len() int        { sorterCount++; sorterMap["x"] = 1; return 0 }
func (boxedPrinter) String() string { printCount++; printMap["x"] = 1; return "" }

func (boxedSorter) Less(i, j int) bool { return false }
func (boxedSorter) Swap(i, j int)      {}

// TestGlobalBoxed checks that the model rejects a global that a test fills
// through an interface value created by package initialization.
func TestGlobalBoxed(t *testing.T) {
	inVar.store()
	inField.p.store()
	inMap["a"].store()
	inFunc.store()
	sort.Sort(inSorter)
	_ = fmt.Sprint(inPrinter)
	for name, setup := range map[string]func(*schedtest.Scenario){
		"varMap":       func(s *schedtest.Scenario) { s.Go("", func(*schedtest.Actor) { _ = len(varMap) }) },
		"fieldMap":     func(s *schedtest.Scenario) { s.Go("", func(*schedtest.Actor) { _ = len(fieldMap) }) },
		"genericMap":   func(s *schedtest.Scenario) { s.Go("", func(*schedtest.Actor) { _ = len(genericMap) }) },
		"funcMap":      func(s *schedtest.Scenario) { s.Go("", func(*schedtest.Actor) { _ = len(funcMap) }) },
		"sorterMap":    func(s *schedtest.Scenario) { s.Go("", func(*schedtest.Actor) { _ = len(sorterMap) }) },
		"printMap":     func(s *schedtest.Scenario) { s.Go("", func(*schedtest.Actor) { _ = len(printMap) }) },
		"varCount":     func(s *schedtest.Scenario) { s.Go("", func(*schedtest.Actor) { varCount++ }) },
		"fieldCount":   func(s *schedtest.Scenario) { s.Go("", func(*schedtest.Actor) { fieldCount++ }) },
		"genericCount": func(s *schedtest.Scenario) { s.Go("", func(*schedtest.Actor) { genericCount++ }) },
		"funcCount":    func(s *schedtest.Scenario) { s.Go("", func(*schedtest.Actor) { funcCount++ }) },
		"sorterCount":  func(s *schedtest.Scenario) { s.Go("", func(*schedtest.Actor) { sorterCount++ }) },
		"printCount":   func(s *schedtest.Scenario) { s.Go("", func(*schedtest.Actor) { printCount++ }) },
	} {
		_, err := schedtest.Compile(setup)
		if err == nil || !strings.Contains(err.Error(), "unsupported mutable global github.com/loov/schedtest/internal/modeltest."+name) {
			t.Errorf("%s: want a rejection, got %v", name, err)
		}
	}
}

// Initialization stores the functions below in variables. Only scenarios run
// those in the first group. Each fills the map and the counter that share
// its name.
var (
	setupMap, tableMap, hookMap, setterMap = map[string]int{}, map[string]int{}, map[string]int{}, map[string]int{}
	setupCount, hookCount                  int

	setupVar = func(s *schedtest.Scenario) {
		s.Go("", func(a *schedtest.Actor) {
			setupMap["x"]++
			setupCount++
			if len(setupMap) != 1 || setupCount != 1 {
				a.Fatal("wrong start")
			}
		})
	}
	setupTable = []struct{ setup func(*schedtest.Scenario) }{{func(s *schedtest.Scenario) {
		s.Go("", func(a *schedtest.Actor) {
			tableMap["x"]++
			if len(tableMap) != 1 {
				a.Fatal("wrong start")
			}
		})
	}}}
	fillHook   = func() { hookMap["x"]++; hookCount++ }
	setterHook func()

	ranMap, initRanMap, calledMap, passedMap = map[string]int{}, map[string]int{}, map[string]int{}, map[string]int{}

	ranHook     = func() { ranMap["x"]++ }
	initRanHook = func() { initRanMap["x"]++ }
	calledHook  func()
	passedHook  = func() { passedMap["x"]++ }
)

func fillSetter()          { setterMap["x"]++ }
func setSetter(f func())   { setterHook = f }
func fillCalled()          { calledMap["x"]++ }
func setAndCall(f func())  { calledHook = f; f() }
func callNow(f func()) int { f(); return 0 }

func init() { setSetter(fillSetter); initRanHook(); setAndCall(fillCalled) }

// TestGlobalStoredFunction checks that a function that initialization only
// stores does not count as initialization, unless a test or initialization
// also calls it.
func TestGlobalStoredFunction(t *testing.T) {
	ranHook()
	callNow(passedHook)
	if len(ranMap) != 1 || len(initRanMap) != 1 || len(calledMap) != 1 || len(passedMap) != 1 {
		t.Fatal("the hooks did not run")
	}
	schedtest.Check(t, setupVar, schedtest.Options{})
	schedtest.Check(t, setupTable[0].setup, schedtest.Options{})
	schedtest.Check(t, func(s *schedtest.Scenario) {
		s.Go("", func(a *schedtest.Actor) {
			fillHook()
			setterHook()
			if len(hookMap) != 1 || len(setterMap) != 1 || hookCount != 1 {
				a.Fatal("wrong start")
			}
		})
	}, schedtest.Options{})
	for name, setup := range map[string]func(*schedtest.Scenario){
		"ranMap":     func(s *schedtest.Scenario) { s.Go("", func(*schedtest.Actor) { _ = len(ranMap) }) },
		"initRanMap": func(s *schedtest.Scenario) { s.Go("", func(*schedtest.Actor) { _ = len(initRanMap) }) },
		"calledMap":  func(s *schedtest.Scenario) { s.Go("", func(*schedtest.Actor) { _ = len(calledMap) }) },
		"passedMap":  func(s *schedtest.Scenario) { s.Go("", func(*schedtest.Actor) { _ = len(passedMap) }) },
	} {
		_, err := schedtest.Compile(setup)
		if err == nil || !strings.Contains(err.Error(), "unsupported mutable global github.com/loov/schedtest/internal/modeltest."+name) {
			t.Errorf("%s: want a rejection, got %v", name, err)
		}
	}
}

// The methods below change a counter that shares their type's name. Tests
// convert values of the types to interfaces.
var (
	printedCount, loggedCount, helpedCount, readCount, comparedCount, assertedCount int
	stringCount, wrappedCount, sortedCount, keptCount, writtenCount                 int
)

type (
	printedType  struct{ n int }
	loggedType   struct{ n int }
	helpedType   struct{ n int }
	comparedType struct{ n int }
	assertedType struct{ n int }
	stringType   struct{ n int }
	wrappedType  struct{ n int }
	readType     struct{ n int }
	sortedType   struct{ n int }
	keptType     struct{ n int }
	writtenType  struct{ n int }
)

func (p *printedType) push()                       { printedCount++ }
func (p *loggedType) push()                        { loggedCount++ }
func (p *helpedType) push()                        { helpedCount++ }
func (p *helpedType) size() int                    { return p.n }
func (p *comparedType) push()                      { comparedCount++ }
func (p *assertedType) push()                      { assertedCount++ }
func (p stringType) String() string                { stringCount++; return "" }
func (p wrappedType) Error() string                { return "" }
func (p wrappedType) Is(error) bool                { wrappedCount++; return false }
func (p *readType) push()                          { readCount++ }
func (p *readType) Error() string                  { return "" }
func (p sortedType) Len() int                      { sortedCount++; return 0 }
func (p sortedType) Less(i, j int) bool            { return false }
func (p sortedType) Swap(i, j int)                 {}
func (p keptType) push()                           { keptCount++ }
func (p *writtenType) Write(b []byte) (int, error) { writtenCount++; return len(b), nil }

var keptValue any

// logSized logs v and reads its size.
func logSized(tb testing.TB, v interface{ size() int }, args ...any) {
	tb.Log(v)
	tb.Logf("size %d %v", v.size(), args[:len(args):len(args)])
}

// errorText calls a method that belongs to no package.
func errorText(err error) string { return err.Error() }

// logAll passes its arguments on.
func logAll(tb testing.TB, args ...any) { tb.Log(args...) }

// TestGlobalPrinted checks that printing or comparing a value in a test does
// not count as running its methods, except those that print it.
func TestGlobalPrinted(t *testing.T) {
	printed, logged, helped, compared := &printedType{}, &loggedType{}, &helpedType{}, &comparedType{}
	t.Logf("%+v", printed)
	defer t.Log(printed)
	_, _ = fmt.Sprint(printed), fmt.Errorf("%v", printed)
	log.New(io.Discard, "", 0).Print(logged)
	logAll(t, logged)
	logSized(t, helped)
	_ = errorText(&readType{})
	if !reflect.DeepEqual(compared, &comparedType{}) || any(compared) == nil {
		t.Fatal("not equal")
	}
	if v, ok := any(&assertedType{}).(*assertedType); !ok {
		t.Fatal(v)
	}
	_ = fmt.Sprint(stringType{})
	_ = errors.Is(fmt.Errorf("%w", wrappedType{}), errKept)
	sort.Sort(sortedType{})
	keptValue = keptType{}
	fmt.Fprint(&writtenType{}, "x")
	if stringCount != 1 || wrappedCount != 1 || sortedCount != 1 || writtenCount != 1 {
		t.Fatal("the methods did not run")
	}
	for _, tt := range []struct {
		name, writer string
		setup        func(*schedtest.Scenario)
	}{
		{"printedCount", "", func(s *schedtest.Scenario) { s.Go("", func(*schedtest.Actor) { new(printedType).push() }) }},
		{"loggedCount", "", func(s *schedtest.Scenario) { s.Go("", func(*schedtest.Actor) { new(loggedType).push() }) }},
		{"helpedCount", "", func(s *schedtest.Scenario) { s.Go("", func(*schedtest.Actor) { new(helpedType).push() }) }},
		{"readCount", "", func(s *schedtest.Scenario) { s.Go("", func(*schedtest.Actor) { new(readType).push() }) }},
		{"comparedCount", "", func(s *schedtest.Scenario) { s.Go("", func(*schedtest.Actor) { new(comparedType).push() }) }},
		{"assertedCount", "", func(s *schedtest.Scenario) { s.Go("", func(*schedtest.Actor) { new(assertedType).push() }) }},
		{"stringCount", "(stringType).String", func(s *schedtest.Scenario) { s.Go("", func(*schedtest.Actor) { stringCount++ }) }},
		{"wrappedCount", "(wrappedType).Is", func(s *schedtest.Scenario) { s.Go("", func(*schedtest.Actor) { wrappedCount++ }) }},
		{"sortedCount", "(sortedType).Len", func(s *schedtest.Scenario) { s.Go("", func(*schedtest.Actor) { sortedCount++ }) }},
		{"keptCount", "(keptType).push", func(s *schedtest.Scenario) { s.Go("", func(*schedtest.Actor) { keptCount++ }) }},
		{"writtenCount", "(*writtenType).Write", func(s *schedtest.Scenario) { s.Go("", func(*schedtest.Actor) { writtenCount++ }) }},
	} {
		_, err := schedtest.Compile(tt.setup)
		want := "modeltest." + tt.name + " (" + tt.writer + " can change it before the scenario starts)"
		if tt.writer == "" && err != nil || tt.writer != "" && (err == nil || !strings.Contains(err.Error(), want)) {
			t.Errorf("%s: got %v, want a rejection: %q", tt.name, err, tt.writer)
		}
	}
}

type limit int

func (l *limit) bump()    { *l++ }
func (l *limit) get() int { return int(*l) }

func keepLimit(*limit)      {}
func fixedLimit(*limit) int { return 7 }

// A test bumps testLimit and initialization bumps initLimit. Only a scenario
// bumps readLimit.
var testLimit, initLimit, readLimit limit = 5, 5, 5

func init() { bumpInitLimit() }

func bumpInitLimit() { initLimit.bump() }

// TestGlobalReplaced checks that a replaced method counts as a read only in
// code the interpreter runs. A test and package initialization call the
// original, which can change the variable before the scenario starts.
func TestGlobalReplaced(t *testing.T) {
	testLimit.bump()
	if testLimit != 6 || initLimit != 6 || readLimit.get() != 5 {
		t.Fatal("wrong start values")
	}
	bump := map[string]string{"modeltest.limit.bump": schedtest.Replacement(keepLimit)}
	get := map[string]string{"modeltest.limit.get": schedtest.Replacement(fixedLimit)}
	for _, tt := range []struct {
		name    string
		replace map[string]string
		reject  bool
		setup   func(*schedtest.Scenario)
	}{
		{"testLimit", bump, true, func(s *schedtest.Scenario) {
			s.Go("", func(*schedtest.Actor) { testLimit.bump() })
		}},
		{"testLimit", bump, true, func(s *schedtest.Scenario) {
			s.Go("", func(*schedtest.Actor) { _ = testLimit; testLimit.bump() })
		}},
		{"initLimit", bump, true, func(s *schedtest.Scenario) {
			s.Go("", func(*schedtest.Actor) { initLimit.bump() })
		}},
		{"readLimit", bump, false, func(s *schedtest.Scenario) {
			s.Go("", func(*schedtest.Actor) { readLimit.bump() })
		}},
		// The test reads readLimit with the original method.
		{"readLimit", get, false, func(s *schedtest.Scenario) {
			s.Go("", func(*schedtest.Actor) { _ = readLimit.get() })
		}},
	} {
		_, err := schedtest.ModelConfig{Replace: tt.replace}.Compile(tt.setup)
		if tt.reject != (err != nil) || err != nil && !strings.Contains(err.Error(), "modeltest."+tt.name) {
			t.Errorf("%s %v: got %v, want a rejection: %v", tt.name, tt.replace, err, tt.reject)
		}
	}
}

// BenchmarkCompileSentinel compiles a scenario that reads package-level
// variables, whose checks look at all test and initialization code.
func BenchmarkCompileSentinel(b *testing.B) {
	setup := func(s *schedtest.Scenario) {
		s.Go("", func(*schedtest.Actor) {
			if errKept == nil {
				kept["x"]++
				idleCount++
			}
		})
	}
	if _, err := schedtest.Compile(setup); err != nil {
		b.Fatal(err)
	}
	for b.Loop() {
		if _, err := schedtest.Compile(setup); err != nil {
			b.Fatal(err)
		}
	}
}

type jsonCounter[T any] struct{}

var jsonValue any = &jsonCounter[int]{}
var jsonWrites int

func (*jsonCounter[T]) MarshalJSON() ([]byte, error) { jsonWrites++; return []byte("1"), nil }
func encodeBox(v any)                                { _, _ = json.Marshal(v) }

type printedJSON struct{}

var printedBox any = printedJSON{}
var printedWrites int

func (printedJSON) MarshalJSON() ([]byte, error) { printedWrites++; return []byte("1"), nil }

func TestGlobalBoxedLibraryCall(t *testing.T) {
	t.Log(printedBox)
	if _, err := schedtest.Compile(readBoxedLibraryGlobal); err != nil {
		t.Error(err)
	}
	encodeBox(jsonValue)
	_, err := schedtest.Compile(func(s *schedtest.Scenario) { s.Go("read", func(*schedtest.Actor) { _ = jsonWrites }) })
	if err == nil || !strings.Contains(err.Error(), "unsupported mutable global") {
		t.Fatal(err)
	}
}

func readBoxedLibraryGlobal(s *schedtest.Scenario) {
	s.Go("read", func(*schedtest.Actor) { _ = printedWrites })
}

// Change the imported globals only in the model source so other tests
// in this package still see their original values.
func TestImportedSentinel(t *testing.T) {
	cfg, err := importedSentinel()
	if err != nil {
		t.Fatal(err)
	}
	for _, setup := range []func(*schedtest.Scenario){
		func(s *schedtest.Scenario) { s.Go("read", func(*schedtest.Actor) { _ = io.Discard == nil }) },
		func(s *schedtest.Scenario) { s.Go("read", func(*schedtest.Actor) { _ = io.EOF == nil }) },
		func(s *schedtest.Scenario) { s.Go("read", func(*schedtest.Actor) { _ = io.ErrClosedPipe == nil }) },
	} {
		if _, err := cfg.Compile(setup); err == nil || !strings.Contains(err.Error(), "unsupported mutable global io.") {
			t.Errorf("want a reassigned global error, got %v", err)
		}
	}
	if _, err := cfg.Compile(func(s *schedtest.Scenario) { s.Go("read", func(*schedtest.Actor) { _ = io.ErrUnexpectedEOF == nil }) }); err != nil {
		t.Error(err)
	}
}

type nestedPrinter[T any] struct{ Value T }
type nestedKey int
type nestedValue int
type nestedRead int

var keyWrites, valueWrites, readOnly int

func (nestedKey) String() string    { keyWrites++; return "" }
func (*nestedValue) String() string { valueWrites++; return "" }
func (nestedRead) String() string   { return fmt.Sprint(readOnly) }

func TestGlobalNestedPrint(t *testing.T) {
	type alias = nestedPrinter[[]map[nestedKey][1]*nestedValue]
	printBox := func(x any) { _ = fmt.Sprint(x) }
	printBox(&alias{Value: []map[nestedKey][1]*nestedValue{{1: {new(nestedValue)}}}})
	printBox(struct{ X nestedRead }{})
	for _, setup := range []func(*schedtest.Scenario){
		func(s *schedtest.Scenario) { s.Go("read", func(*schedtest.Actor) { _ = keyWrites }) },
		func(s *schedtest.Scenario) { s.Go("read", func(*schedtest.Actor) { _ = valueWrites }) },
	} {
		if _, err := schedtest.Compile(setup); err == nil || !strings.Contains(err.Error(), "unsupported mutable global") {
			t.Errorf("want a nested writer, got %v", err)
		}
	}
	if _, err := schedtest.Compile(readNestedPrintGlobal); err != nil {
		t.Error(err)
	}
}

func readNestedPrintGlobal(s *schedtest.Scenario) {
	s.Go("read", func(*schedtest.Actor) { _ = readOnly })
}

type sliceElement[T any] struct{ Value T }
type arrayElement struct{}
type valueElement struct{}

func (*valueElement) String() string { valueElementWrites++; return "" }

var sliceWrites, arrayWrites, valueElementWrites int

func (*sliceElement[T]) MarshalJSON() ([]byte, error) { sliceWrites++; return []byte("0"), nil }
func (*arrayElement) MarshalJSON() ([]byte, error)    { arrayWrites++; return []byte("0"), nil }
func (*valueElement) MarshalJSON() ([]byte, error)    { valueElementWrites++; return []byte("0"), nil }

func TestGlobalAddressableElements(t *testing.T) {
	type nested = nestedPrinter[[1]arrayElement]
	encodeBox([]sliceElement[int]{{}})
	encodeBox(&nested{})
	encodeBox(map[string]valueElement{"key": {}})
	encodeBox([1]valueElement{})
	encodeBox(valueElement{})
	_ = fmt.Sprint([]valueElement{{}})
	if sliceWrites == 0 || arrayWrites == 0 || valueElementWrites != 0 {
		t.Fatal("wrong calls to MarshalJSON")
	}
	for name, setup := range map[string]func(*schedtest.Scenario){
		"sliceWrites": func(s *schedtest.Scenario) { s.Go("", func(*schedtest.Actor) { _ = sliceWrites }) },
		"arrayWrites": func(s *schedtest.Scenario) { s.Go("", func(*schedtest.Actor) { _ = arrayWrites }) },
	} {
		if _, err := schedtest.Compile(setup); err == nil || !strings.Contains(err.Error(), "modeltest."+name) {
			t.Errorf("want rejection of %s, got %v", name, err)
		}
	}
	schedtest.Check(t, checkAddressableElements, schedtest.Options{})
}

func checkAddressableElements(s *schedtest.Scenario) {
	s.Go("", func(*schedtest.Actor) {
		if valueElementWrites != 0 {
			panic("unexpected MarshalJSON")
		}
	})
}

type embeddedField[T any] struct{ Value T }
type promotedValue struct{}
type promotedPointer struct{}
type privateValue struct{}

var promotedWrites, promotedPointerWrites, privateWrites int

func (promotedValue) MarshalJSON() ([]byte, error) { promotedWrites++; return []byte("0"), nil }
func (*promotedPointer) MarshalJSON() ([]byte, error) {
	promotedPointerWrites++
	return []byte("0"), nil
}
func (privateValue) MarshalJSON() ([]byte, error) { privateWrites++; return []byte("0"), nil }

func TestGlobalPromotedField(t *testing.T) {
	type alias = embeddedField[promotedPointer]
	encodeBox(struct{ embeddedField[promotedValue] }{})
	encodeBox(struct{ *alias }{new(alias)})
	encodeBox(struct{ hidden embeddedField[privateValue] }{})
	if promotedWrites == 0 || promotedPointerWrites == 0 || privateWrites != 0 {
		t.Fatal("unexpected JSON callbacks")
	}
	for _, setup := range []func(*schedtest.Scenario){
		func(s *schedtest.Scenario) { s.Go("read", func(*schedtest.Actor) { _ = promotedWrites }) },
		func(s *schedtest.Scenario) { s.Go("read", func(*schedtest.Actor) { _ = promotedPointerWrites }) },
	} {
		if _, err := schedtest.Compile(setup); err == nil || !strings.Contains(err.Error(), "unsupported mutable global") {
			t.Errorf("want rejection of promoted writer, got %v", err)
		}
	}
	schedtest.Check(t, checkPromotedField, schedtest.Options{})
}

func checkPromotedField(s *schedtest.Scenario) {
	s.Go("read", func(*schedtest.Actor) {
		if privateWrites != 0 {
			panic("private field marshaled")
		}
	})
}

type wrapCallback struct{}

var wrappedBox any = wrapCallback{}
var boxedCalls int

func (wrapCallback) Error() string { return "wrapped" }
func (wrapCallback) Is(error) bool { boxedCalls++; return false }

func TestGlobalWrappedBox(t *testing.T) {
	format := "%w"
	wrap := func(x any) error { return fmt.Errorf(format, x) }
	_ = errors.Is(wrap(wrappedBox), io.EOF)
	if boxedCalls == 0 {
		t.Fatal("missing Is call")
	}
	_, err := schedtest.Compile(func(s *schedtest.Scenario) { s.Go("read", func(*schedtest.Actor) { _ = boxedCalls }) })
	if err == nil || !strings.Contains(err.Error(), "unsupported mutable global") {
		t.Fatalf("want rejection of boxed writer, got %v", err)
	}
}

type decodedKey struct{}
type decodedValue[T ~int] struct{ N T }

var decodedKeyWrites, decodedValueWrites int
var decodeOffset = 5

func (*decodedKey) UnmarshalText([]byte) error {
	decodedKeyWrites++
	return nil
}

func (v *decodedValue[T]) UnmarshalJSON([]byte) error {
	decodedValueWrites++
	v.N = T(decodeOffset)
	return nil
}

func TestGlobalDecodedMap(t *testing.T) {
	type entries = map[decodedKey][1]decodedValue[int]
	var data entries
	decode := func(dst any) error { return json.Unmarshal([]byte(`{"key":[{}]}`), dst) }
	if err := decode(&data); err != nil {
		t.Fatal(err)
	}
	if decodedKeyWrites == 0 || decodedValueWrites == 0 || data[decodedKey{}][0].N != 5 {
		t.Fatal("missing map callbacks")
	}
	for name, setup := range map[string]func(*schedtest.Scenario){
		"decodedKeyWrites":   func(s *schedtest.Scenario) { s.Go("read", func(*schedtest.Actor) { _ = decodedKeyWrites }) },
		"decodedValueWrites": func(s *schedtest.Scenario) { s.Go("read", func(*schedtest.Actor) { _ = decodedValueWrites }) },
	} {
		if _, err := schedtest.Compile(setup); err == nil || !strings.Contains(err.Error(), "modeltest."+name) {
			t.Errorf("want rejection of %s, got %v", name, err)
		}
	}
	schedtest.Check(t, checkDecodedMap, schedtest.Options{})
}

func checkDecodedMap(s *schedtest.Scenario) {
	s.Go("read", func(*schedtest.Actor) {
		if decodeOffset != 5 {
			panic("wrong decode offset")
		}
	})
}

type promotedPrinter int

var promotedPrints int

func (promotedPrinter) String() string { promotedPrints++; return "printed" }

func TestGlobalPromotedPrint(t *testing.T) {
	type alias = embeddedField[promotedPrinter]
	printBox := func(x any) { _ = fmt.Sprint(x) }
	printBox(struct{ alias }{})
	if promotedPrints == 0 {
		t.Fatal("missing String call")
	}
	_, err := schedtest.Compile(func(s *schedtest.Scenario) {
		s.Go("read", func(*schedtest.Actor) { _ = promotedPrints })
	})
	if err == nil || !strings.Contains(err.Error(), "modeltest.promotedPrints") {
		t.Fatalf("want rejection of promoted writer, got %v", err)
	}
}

func TestIODiscard(t *testing.T) {
	schedtest.ModelConfig{}.Check(t, func(s *schedtest.Scenario) {
		s.Go("discard", func(a *schedtest.Actor) {
			n, err := io.Discard.Write([]byte("abc"))
			if err != nil || n != 3 {
				panic("discard")
			}
		})
	}, schedtest.Options{})
}

type fromTypeFor struct{}
type fromTypeOf struct{}
type fromValueOf struct{}

var typeForWrites, typeOfWrites, valueOfWrites int

func (*fromTypeFor) Touch() { typeForWrites++ }
func (*fromTypeOf) Touch()  { typeOfWrites++ }
func (*fromValueOf) Touch() { valueOfWrites++ }

func reflectedType[T any]() reflect.Type { return reflect.TypeFor[T]() }
func boxedType(x any) reflect.Type       { return reflect.TypeOf(x) }

func TestGlobalReflectedPointer(t *testing.T) {
	valueOf := reflect.ValueOf
	for _, typ := range []reflect.Type{reflectedType[fromTypeFor](), boxedType(fromTypeOf{}), valueOf(fromValueOf{}).Type()} {
		reflect.New(typ).Interface().(interface{ Touch() }).Touch()
	}
	for name, setup := range map[string]func(*schedtest.Scenario){
		"typeForWrites": func(s *schedtest.Scenario) { s.Go("op", func(*schedtest.Actor) { _ = typeForWrites }) },
		"typeOfWrites":  func(s *schedtest.Scenario) { s.Go("op", func(*schedtest.Actor) { _ = typeOfWrites }) },
		"valueOfWrites": func(s *schedtest.Scenario) { s.Go("op", func(*schedtest.Actor) { _ = valueOfWrites }) },
	} {
		if _, err := schedtest.Compile(setup); err == nil || !strings.Contains(err.Error(), "modeltest."+name) {
			t.Errorf("want rejection of %s, got %v", name, err)
		}
	}
}

type fromReturn struct{}
type fromClosure struct{}
type fromMap struct{}
type fromGlobal struct{}

var returnWrites, closureWrites, mapWrites, globalWrites int

func (*fromReturn) Touch()  { returnWrites++ }
func (*fromClosure) Touch() { closureWrites++ }
func (*fromMap) Touch()     { mapWrites++ }
func (*fromGlobal) Touch()  { globalWrites++ }

func returnBox[T any](v T) any { return v }

var storedBox any = fromGlobal{}

func TestGlobalReflectedEscape(t *testing.T) {
	var saved any = fromClosure{}
	f := func() any { return saved }
	m := map[int]any{1: fromMap{}}
	for _, x := range []any{returnBox(fromReturn{}), f(), m[1], storedBox} {
		reflect.New(reflect.TypeOf(x)).Interface().(interface{ Touch() }).Touch()
	}
	for name, setup := range map[string]func(*schedtest.Scenario){
		"returnWrites":  func(s *schedtest.Scenario) { s.Go("op", func(*schedtest.Actor) { _ = returnWrites }) },
		"closureWrites": func(s *schedtest.Scenario) { s.Go("op", func(*schedtest.Actor) { _ = closureWrites }) },
		"mapWrites":     func(s *schedtest.Scenario) { s.Go("op", func(*schedtest.Actor) { _ = mapWrites }) },
		"globalWrites":  func(s *schedtest.Scenario) { s.Go("op", func(*schedtest.Actor) { _ = globalWrites }) },
	} {
		if _, err := schedtest.Compile(setup); err == nil || !strings.Contains(err.Error(), "modeltest."+name) {
			t.Errorf("want rejection of %s, got %v", name, err)
		}
	}
}

func importedSentinel() (schedtest.ModelConfig, error) {
	const file = "global_content_test.go"
	src, err := os.ReadFile(file)
	if err != nil {
		return schedtest.ModelConfig{}, err
	}
	src = append(src, `
func changeError[T any](p *T, x T) { *p = x }
func TestReplaceEOF(t *testing.T) { io.EOF = errors.New("changed") }
func TestReplaceDiscard(t *testing.T) { changeError(&io.Discard, nil) }
func init() { changeError(&io.ErrClosedPipe, io.ErrUnexpectedEOF) }
`...)
	return schedtest.ModelConfig{Overlay: map[string][]byte{file: src}}, nil
}

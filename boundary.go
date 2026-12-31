package schedtest

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/loov/schedtest/internal/command"
	"github.com/loov/schedtest/internal/gosource"
	"github.com/loov/schedtest/internal/proctree"
)

// Run runs body in a test binary with compiled scenarios. Call it once
// from a top-level test and put setup, subtests and cleanup inside body.
// By default the parent starts a child for that test. Initialization
// and code outside body run again in the child. In a package using
// CompiledTestMain, all selected tests already share one child.
//
// Use [Check] for a single search or [Compile] to reuse a machine.
// Select SharedMemory, Mode, ReusePools and resource limits inside body.
// Declare changes to the modeled source with [RunWithVariants].
func Run(t *testing.T, body func(*testing.T)) {
	t.Helper()
	RunWithVariants(t, nil, body)
}

// RunWithVariants runs body once in a child built with the declared
// Overlay, Replace, Reject, Yield, Sentinels, FreshGlobals and Pools
// settings. Use the matching config when compiling inside body.
// Mode can change at runtime. Declare SharedMemory with a source variant
// to request that layout. Ordinary Run configurations remain available.
//
// Keep configs deterministic. A per-test child constructs them again.
// With CompiledTestMain, declare the variants in TestMain as well.
// Source changes affect only modeled code. Native replay cannot apply
// source overlays.
func RunWithVariants(t *testing.T, configs []ModelConfig, body func(*testing.T)) {
	t.Helper()
	sources, err := declaredSources(configs)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(t.Name(), "/") {
		t.Fatal("schedtest: call Run at the top level and put subtests inside it")
	}
	if _, loaded := boundaries.LoadOrStore(t, true); loaded {
		t.Fatal("schedtest: use one Run per test")
	}
	t.Cleanup(func() { boundaries.Delete(t) })
	if compiledChild {
		// In a package-wide child the Go testing driver owns the
		// result. Only a per-test parent waits for a result file.
		if childResult == "" {
			body(t)
			return
		}
		if sources.key() != childSources {
			t.Fatal("schedtest: declared source variants changed between parent and child")
		}
		runBody(t, body)
		return
	}
	filter, err := command.ChildFilter(t.Name(), flag.Lookup("test.run").Value.String())
	if err != nil {
		t.Fatal(err)
	}
	args := []string{"-test.run=" + filter}
	// The parent already repeats the test for each -cpu and -count.
	args = append(args, fmt.Sprintf("-test.cpu=%d", runtime.GOMAXPROCS(0)))
	out, state := runBoundary(t, "test", sources, args)
	switch state {
	case "skip":
		t.Skip(out)
	case "pass":
		if testing.Verbose() {
			t.Log(out)
		}
	default:
		t.Fatalf("schedtest: compiled test %s failed (result %q)\n%s", t.Name(), state, out)
	}
}

func runBoundary(t testing.TB, kind string, sources sourceVariants, flags []string) (string, string) {
	t.Helper()
	if childResult != "" {
		t.Fatal("schedtest: child has no compiled runner")
	}
	dir := t.TempDir()
	binary, err := testBinaryForSources(t, dir, sources)
	if err != nil {
		t.Fatal("schedtest: compiling test package:", err)
	}
	result := filepath.Join(dir, "result")
	// The parent consumed the CLI request at startup. The compiled child
	// runs the selected test and must send its failures to the same CLI.
	req := command.Current
	var args []string
	if req.Reports != "" {
		args = append(args, req.Marker())
	}
	// Reserve a unique file even if the child dies before testing starts
	// the profiler. The CLI must detect an incomplete set of samples.
	if req.Profiles != "" {
		f, err := os.CreateTemp(req.Profiles, "child-*.cpu")
		if err != nil {
			t.Fatal("schedtest: creating CPU profile:", err)
		}
		if err := f.Close(); err != nil {
			t.Fatal("schedtest: closing CPU profile:", err)
		}
		args = append(args, "-test.cpuprofile="+f.Name())
	}
	args = append(args, flags...)
	if test, ok := t.(*testing.T); ok {
		if deadline, ok := test.Deadline(); ok {
			args = append(args, "-test.timeout="+time.Until(deadline).String())
		}
	}
	if testing.Short() {
		args = append(args, "-test.short")
	}
	if testing.Verbose() {
		args = append(args, "-test.v")
	}
	for _, key := range []string{"test.skip", "test.parallel", "test.failfast", "test.fullpath", "test.artifacts", "test.outputdir"} {
		if f := flag.Lookup(key); f != nil && f.Value.String() != "" {
			args = append(args, "-"+key+"="+f.Value.String())
		}
	}
	var inputs string
	if log := flag.Lookup("test.testlogfile"); log != nil && log.Value.String() != "" {
		inputs = filepath.Join(dir, "inputs")
		args = append(args, "-test.testlogfile="+inputs)
	}
	args, err = command.AppendPackageArgs(args, os.Args[1:])
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	ctx := t.Context()
	err = proctree.RunBinary(ctx, func() *exec.Cmd {
		cmd := exec.CommandContext(ctx, binary, args...)
		cmd.Dir = startDir
		cmd.Env = append(cmd.Environ(), boundaryResult+"="+result, boundarySources+"="+sources.key())
		if req.Reports != "" {
			cmd.Env = req.Environ(cmd.Env)
		}
		cmd.WaitDelay = time.Second
		cmd.Stdout, cmd.Stderr = &out, &out
		return cmd
	})
	state, readErr := os.ReadFile(result) //nolint:forbidigo // Child build artifact outside the source overlay.
	if err != nil || readErr != nil {
		if err == nil {
			err = readErr
		}
		t.Fatalf("schedtest: compiled %s %s failed (%v, result %q)\n%s", kind, t.Name(), err, state, &out)
	}
	if inputs != "" {
		if err := trackInputs(inputs, startDir); err != nil {
			t.Fatal("schedtest: recording child inputs:", err)
		}
	}
	return out.String(), string(state)
}

// Keep the protocol private to this process. A go test launched by a
// callback or a package initializer must start with its own boundary.
var childResult, childSources = takeBoundary()

func takeBoundary() (string, string) {
	result, sources := os.Getenv(boundaryResult), os.Getenv(boundarySources)
	os.Unsetenv(boundaryResult)
	os.Unsetenv(boundarySources)
	return result, sources
}

const boundaryResult = "SCHEDTEST_SSA_RESULT"

type searchMethods interface {
	withExchange(first, count int) searchMethods
	Explore(Options) (Stats, error)
	Explain(Options) string
	replayHistory() func([]Event) []WaitEdge
}

func (m Machine[S]) withExchange(first, count int) searchMethods {
	return m.Interchangeable(first, count)
}

// Storage accounting and checkpoints run on state IDs. Reuse typed
// history only while the original callbacks and initial state match.
func (m Machine[S]) replayHistory() func([]Event) []WaitEdge {
	if m.History == nil {
		if direct := m.unmodifiedTypedMachine(); direct != nil {
			return direct.replayHistory()
		}
	}
	return m.History
}

var (
	boundaries       sync.Map
	compiledPackages childCache
)

const boundarySources = "SCHEDTEST_SSA_SOURCES"

type childKey struct {
	sources string
	build   gosource.TestKey
}

// Coalesce simultaneous requests for each build, then keep just
// the last successful executable. Each variant can be many megabytes.
type childCache struct {
	builds sync.Map // key to *childBuild, removed on completion
	last   atomic.Pointer[compiledPackage]
}

type childBuild struct {
	done   chan struct{}
	result *compiledPackage
}

type compiledPackage struct {
	key  childKey
	code []byte
	err  error
}

func (c *childCache) load(ctx context.Context, key childKey, build func() ([]byte, error)) ([]byte, error) {
	own := &childBuild{done: make(chan struct{})}
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		v, waiting := c.builds.LoadOrStore(key, own)
		if !waiting {
			break
		}
		pending := v.(*childBuild)
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-pending.done:
			if result := pending.result; result != nil {
				return result.code, result.err
			}
			// The previous owner was canceled. Compete for the next build.
		}
	}
	defer close(own.done)
	defer c.builds.Delete(key)
	if last := c.last.Load(); last != nil && last.key == key {
		own.result = last
		return last.code, nil
	}
	code, err := build()
	if err != nil && ctx.Err() != nil {
		return nil, ctx.Err()
	}
	own.result = &compiledPackage{key, code, err}
	if err == nil {
		c.last.Store(own.result)
	}
	return code, err
}

func testBinaryForSources(t testing.TB, dir string, sources sourceVariants) (string, error) {
	t.Helper()
	var inputs *gosource.TestLog
	log := flag.Lookup("test.testlogfile")
	if log != nil && log.Value.String() != "" {
		inputs = &gosource.TestLog{Observe: observeFile}
	}
	bin, err := loadOrBuildChild(gosource.Build{Context: t.Context()}, dir, sources, t.Log, inputs)
	if err == nil && inputs != nil && inputs.Incomplete {
		err = discardTestLog(log.Value.String())
	}
	return bin, err
}

// Go must skip its result cache if an edit has untracked inputs.
// Clear the header without moving the testing driver's write offset.
// If the header is still buffered, discard the file instead.
func discardTestLog(path string) error {
	info, err := os.Stat(path)
	if err == nil {
		if info.Size() == 0 {
			err = os.Remove(path)
		} else {
			err = os.Truncate(path, 0)
		}
	}
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

func loadOrBuildChild(b gosource.Build, dir string, sources sourceVariants, log func(...any), inputs *gosource.TestLog) (string, error) {
	bin := filepath.Join(dir, "compiled.test")
	built := false
	settings, err := b.TestKey(startDir)
	if err != nil {
		return "", err
	}
	key := childKey{sources.key(), settings}
	if b.Context == nil {
		b.Context = context.Background()
	}
	code, err := compiledPackages.load(b.Context, key, func() ([]byte, error) {
		lock, err := lockChildBuild(b.Context, childCachePath(sources))
		if err != nil {
			return nil, err
		}
		if lock != nil {
			defer lock.Close()
		}
		cache := lookupBuildCache(b, sources, inputs)
		if code := cache.read(); code != nil {
			log("schedtest: reusing compiled tests")
			return code, nil
		}
		log("schedtest: building compiled tests")
		built = true
		code, err := buildChild(b, dir, sources)
		// Avoid caching a build if its inputs changed during compilation.
		if err == nil && cache.path != "" && lookupBuildCache(b, sources, nil) == cache {
			cache.write(code)
		}
		return code, err
	})
	if err != nil {
		return "", err
	}
	if !built {
		if err := os.WriteFile(bin, code, 0700); err != nil {
			return "", err
		}
	}
	return bin, nil
}

// A zero exit status alone is insufficient. TestMain can suppress
// failures, and testing also succeeds when the filter selects no test.
func runBody(t *testing.T, body func(*testing.T)) {
	t.Helper()
	path := childResult
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600) //nolint:forbidigo // Child build artifact outside the source overlay.
	if err != nil {
		t.Fatal("schedtest: cannot start compiled test:", err)
	}
	t.Cleanup(func() {
		state := "pass"
		if t.Failed() {
			state = "fail"
		} else if t.Skipped() {
			state = "skip"
		}
		if _, err := fmt.Fprint(f, state); err != nil {
			t.Error(err)
		}
		if err := f.Close(); err != nil {
			t.Error(err)
		}
	})
	body(t)
}

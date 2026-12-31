package schedtest

import (
	"context"
	"crypto/sha256"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/loov/schedtest/internal/gosource"
	"github.com/loov/schedtest/internal/search"
)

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
	settings, err := b.TestKey(search.StartDir)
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

var compiledPackages childCache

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

// Keep the last successful build per checkout and package. Cache errors
// only cost a rebuild. The caller still reports errors from the real build.
type boundaryCache struct {
	path string
	key  [32]byte
}

func childCacheDir() string {
	dir := os.Getenv("SCHEDTEST_SSA_CACHE")
	switch dir {
	case "off":
		return ""
	case "":
		base, err := os.UserCacheDir()
		if err != nil {
			return ""
		}
		dir = filepath.Join(base, "schedtest")
	}
	if !filepath.IsAbs(dir) {
		return ""
	}
	dir = filepath.Join(dir, "ssa-v1")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return ""
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0 {
		return ""
	}
	return dir
}

func childCachePath(sources sourceVariants) string {
	dir := childCacheDir()
	if dir == "" {
		return ""
	}
	name := fmt.Sprintf("%x", sha256.Sum256([]byte(search.StartDir)))
	if id := sources.key(); id != "" {
		name += "-" + id
	}
	return filepath.Join(dir, name)
}

// Lock the cache slot before TestInputs. Its go list -export commands
// can themselves start large compilations. A waiter must inspect its
// own inputs after the previous writer has finished.
//
// The handle owns the lock, so a process exit releases it. Leave the
// sidecar in place. Removing it could split waiters across two files.
// If the filesystem cannot lock, keep the atomic cache and build as usual.
func lockChildBuild(ctx context.Context, path string) (*os.File, error) {
	if path == "" {
		return nil, nil
	}
	for delay := 10 * time.Millisecond; ; delay = min(delay*2, 200*time.Millisecond) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		lock, busy := tryBuildLock(path + ".lock")
		if !busy {
			return lock, nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(delay):
		}
	}
}

func lookupBuildCache(b gosource.Build, sources sourceVariants, inputs *gosource.TestLog) boundaryCache {
	path := childCachePath(sources)
	// The test result and the executable have independent caches.
	// Even when we cannot persist a binary, Go can reuse a test pass.
	if path == "" && inputs == nil {
		return boundaryCache{}
	}
	// A model-only edit can import packages absent from the host.
	var variants []map[string][]byte
	for _, v := range sources {
		if len(v.config.Overlay) > 0 {
			variants = append(variants, v.config.Overlay)
		}
	}
	key, err := b.TestInputs(search.StartDir, boundaryTag, inputs, variants...)
	if inputs != nil && err != nil {
		inputs.Incomplete = true
	}
	if err != nil || path == "" {
		return boundaryCache{}
	}
	if id := sources.key(); id != "" {
		key = sha256.Sum256(append(key[:], id...))
	}
	return boundaryCache{path, key}
}

func (c boundaryCache) read() []byte {
	if c.path == "" {
		return nil
	}
	info, err := os.Lstat(c.path)
	if err != nil || !info.Mode().IsRegular() {
		return nil
	}
	data, err := os.ReadFile(c.path) //nolint:forbidigo // Child build artifact outside the source overlay.
	const header = 2 * sha256.Size
	if err != nil || len(data) <= header || [32]byte(data) != c.key {
		return nil
	}
	code := data[header:]
	if sha256.Sum256(code) != [32]byte(data[sha256.Size:]) {
		return nil
	}
	return code
}

// Publish header and executable together. A concurrent reader sees
// either complete build, even if two processes missed at once.
func (c boundaryCache) write(code []byte) {
	f, err := os.CreateTemp(filepath.Dir(c.path), ".build-*")
	if err != nil {
		return
	}
	defer os.Remove(f.Name())
	digest := sha256.Sum256(code)
	for _, data := range [][]byte{c.key[:], digest[:], code} {
		if _, err := f.Write(data); err != nil {
			f.Close()
			return
		}
	}
	if f.Close() == nil {
		os.Rename(f.Name(), c.path)
	}
}

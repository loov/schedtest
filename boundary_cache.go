package schedtest

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/loov/schedtest/internal/gosource"
)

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
	name := fmt.Sprintf("%x", sha256.Sum256([]byte(startDir)))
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

// A package host must discard an incomplete Go test log even when a
// successful compilation makes the failure to cache the binary harmless.
type buildInputs struct {
	observe    func(string)
	incomplete bool
}

func lookupBuildCache(b gosource.Build, sources sourceVariants, inputs *buildInputs) boundaryCache {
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
	var observe func(string)
	if inputs != nil {
		observe = inputs.observe
	}
	key, err := b.TestInputs(startDir, boundaryTag, observe, variants...)
	if inputs != nil && err != nil {
		inputs.incomplete = true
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

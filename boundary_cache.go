package schedtest

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"runtime"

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

func lookupBuildCache(b gosource.Build, sources sourceVariants, observe func(string)) boundaryCache {
	dir := childCacheDir()
	// The test result and the executable have independent caches.
	// Even when we cannot persist a binary, Go can reuse a test pass.
	if dir == "" && observe == nil {
		return boundaryCache{}
	}
	// A model-only edit can import packages absent from the host.
	var variants []map[string][]byte
	for _, v := range sources {
		if len(v.config.Overlay) > 0 {
			variants = append(variants, v.config.Overlay)
		}
	}
	key, err := b.TestInputs(startDir, boundaryTag, observe, variants...)
	if err != nil || dir == "" {
		return boundaryCache{}
	}
	name := fmt.Sprintf("%x", sha256.Sum256([]byte(startDir)))
	if id := sources.key(); id != "" {
		name += "-" + id
		key = sha256.Sum256(append(key[:], id...))
	}
	return boundaryCache{filepath.Join(dir, name), key}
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

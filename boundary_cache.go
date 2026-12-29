package schedtest

import (
	"context"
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

func lookupBuildCache(ctx context.Context, sources sourceVariants) boundaryCache {
	dir := os.Getenv("SCHEDTEST_SSA_CACHE")
	switch dir {
	case "off":
		return boundaryCache{}
	case "":
		base, err := os.UserCacheDir()
		if err != nil {
			return boundaryCache{}
		}
		dir = filepath.Join(base, "schedtest")
	}
	if !filepath.IsAbs(dir) {
		return boundaryCache{}
	}
	dir = filepath.Join(dir, "ssa-v1")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return boundaryCache{}
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0 {
		return boundaryCache{}
	}
	// A model-only edit can import packages absent from the host.
	var variants []map[string][]byte
	for _, v := range sources {
		if len(v.config.Overlay) > 0 {
			variants = append(variants, v.config.Overlay)
		}
	}
	key, err := (gosource.Build{Context: ctx}).TestInputs(startDir, boundaryTag, variants...)
	if err != nil {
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
	data, err := os.ReadFile(c.path)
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

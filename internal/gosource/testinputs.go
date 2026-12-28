package gosource

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"sync"

	"github.com/loov/schedtest/internal/command"
)

// TestInputs identifies the inputs to analysis and TestBinary. The
// private tag can both add and remove files. Ask Go for both graphs and
// include every action ID, since a source edit can change the analysis
// without changing the export data used to compile an importer.
// Include the untagged analysis graph of each model-only overlay.
// The caller keys the declarations and file contents separately.
func (b Build) TestInputs(dir, tag string, variants ...map[string][]byte) ([32]byte, error) {
	var zero [32]byte
	env, err := b.GOFLAGS()
	if err != nil {
		return zero, err
	}
	overlay, err := b.overlay(env)
	if err != nil {
		return zero, err
	}
	h := sha256.New()
	flags := [2][]string{b.testFlags(env, ""), b.testFlags(env, tag)}
	// Each command stages plans in a fresh directory. An exploration
	// of ./... can also stage files outside this package's graph.
	// Use go list below for the logical names and build IDs of both
	// graphs. Keep the actual paths for go list and the test log.
	keyFlags, keyOverlay := flags, overlay
	if path := command.Current.Overlay; !Installed && path != "" {
		for i, f := range flags {
			keyFlags[i] = nil
			for _, arg := range f {
				if arg != "-overlay="+path {
					keyFlags[i] = append(keyFlags[i], arg)
				}
			}
		}
		if _, override := flagValue(b.Flags, "overlay"); !override {
			keyOverlay = nil
		}
	}
	if err := json.NewEncoder(h).Encode([]any{runtime.Version(), runtime.GOROOT(), settings(), env, keyFlags, keyOverlay}); err != nil {
		return zero, err
	}
	// Ordinary test binaries omit VCS stamping. A standalone
	// go list -test can otherwise require a working VCS.
	list := func(f []string) ([]byte, error) {
		args := append([]string{"list", "-test", "-deps", "-export", "-buildvcs=false"}, f...)
		args = append(args, "-json=ImportPath,BuildID,Dir,Module,DefaultGODEBUG,GoFiles,CgoFiles,EmbedFiles,Standard", ".")
		return b.goCommand(dir, args...)
	}
	lists := make([][]byte, len(flags), len(flags)+len(variants))
	var errs [2]error
	var g sync.WaitGroup
	for i, f := range flags {
		g.Go(func() { lists[i], errs[i] = list(f) })
	}
	g.Wait()
	for _, err := range errs {
		if err != nil {
			return zero, err
		}
	}
	// Keep staging paths out of the key. Go reports the logical file
	// names and build IDs used by the edited dependency graph.
	for _, edits := range variants {
		data, err := listVariantInputs(overlay, edits, func(path string) ([]byte, error) {
			return list(append(flags[0], "-overlay="+path))
		})
		if err != nil {
			return zero, err
		}
		lists = append(lists, data)
	}
	seen := map[string]bool{}
	// Let Go's separate result cache observe files and directory
	// entries that may be visible only in the tagged build.
	observe := func(path string) {
		if repl, ok := overlay[path]; ok {
			path = repl
		}
		if seen[path] {
			return
		}
		seen[path] = true
		if info, err := os.Stat(path); err == nil && (info.IsDir() || info.Mode().IsRegular()) {
			if f, err := os.Open(path); err == nil {
				f.Close()
			}
		}
	}
	for index, data := range lists {
		var pending map[string][]byte
		if index >= len(flags) {
			pending = maps.Clone(variants[index-len(flags)])
		}
		d := json.NewDecoder(bytes.NewReader(data))
		for d.More() {
			var p struct {
				ImportPath, BuildID, Dir      string
				Standard                      bool
				GoFiles, CgoFiles, EmbedFiles []string
			}
			if err := d.Decode(&p); err != nil {
				return zero, err
			}
			if p.BuildID == "" && p.ImportPath != "unsafe" && len(p.GoFiles)+len(p.CgoFiles) > 0 {
				return zero, fmt.Errorf("missing build ID for %s", p.ImportPath)
			}
			if p.Standard {
				continue
			}
			observe(p.Dir)
			for i, group := range [][]string{p.GoFiles, p.CgoFiles, p.EmbedFiles} {
				isEmbed := i == 2
				for _, path := range group {
					if !filepath.IsAbs(path) {
						path = filepath.Join(p.Dir, path)
					}
					if !isEmbed {
						delete(pending, path)
					}
					observe(path)
				}
			}
		}
		if len(pending) > 0 {
			return zero, fmt.Errorf("edited files absent from the analysis build")
		}
		h.Write(data)
		h.Write([]byte{0})
	}
	return [32]byte(h.Sum(nil)), nil
}

// Stage a model overlay over the caller's flags without changing the
// host or child build. Published binaries never use these paths.
func listVariantInputs(base map[string]string, edits map[string][]byte, list func(string) ([]byte, error)) ([]byte, error) {
	dir, err := os.MkdirTemp("", "schedtest-inputs-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	files := make(map[string]string, len(base)+len(edits))
	maps.Copy(files, base)
	i := 0
	for name, data := range edits {
		file := filepath.Join(dir, fmt.Sprintf("file%d.go", i))
		if err := os.WriteFile(file, data, 0600); err != nil {
			return nil, err
		}
		files[name] = file
		i++
	}
	data, err := json.Marshal(struct{ Replace map[string]string }{files})
	if err != nil {
		return nil, err
	}
	path := filepath.Join(dir, "inputs.json")
	if err := os.WriteFile(path, data, 0600); err != nil {
		return nil, err
	}
	return list(path)
}

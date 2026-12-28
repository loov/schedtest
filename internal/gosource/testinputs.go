package gosource

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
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
func (b Build) TestInputs(dir, tag string) ([32]byte, error) {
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
	var lists [2][]byte
	var errs [2]error
	var g sync.WaitGroup
	for i, f := range flags {
		g.Go(func() {
			// Ordinary test binaries omit VCS stamping. A standalone
			// go list -test can otherwise require a working VCS.
			args := append([]string{"list", "-test", "-deps", "-export", "-buildvcs=false"}, f...)
			args = append(args, "-json=ImportPath,BuildID,Dir,Module,DefaultGODEBUG,GoFiles,CgoFiles,EmbedFiles,Standard", ".")
			lists[i], errs[i] = b.goCommand(dir, args...)
		})
	}
	g.Wait()
	for _, err := range errs {
		if err != nil {
			return zero, err
		}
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
	for _, data := range lists {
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
			for _, group := range [][]string{p.GoFiles, p.CgoFiles, p.EmbedFiles} {
				for _, path := range group {
					if !filepath.IsAbs(path) {
						path = filepath.Join(p.Dir, path)
					}
					observe(path)
				}
			}
		}
		h.Write(data)
		h.Write([]byte{0})
	}
	return [32]byte(h.Sum(nil)), nil
}

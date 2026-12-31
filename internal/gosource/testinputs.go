package gosource

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"github.com/loov/schedtest/internal/command"
)

// TestLog records dependencies for Go's result cache. Incomplete
// means a successful run must skip that cache, even when the binary
// cache has a complete key.
type TestLog struct {
	Observe    func(string)
	Incomplete bool
}

// TestInputs identifies the inputs to analysis and TestBinary. The
// private tag can both add and remove files. Ask Go for both graphs and
// include every action ID, since a source edit can change the analysis
// without changing the export data used to compile an importer.
// Include the untagged analysis graph of each model-only overlay.
// The caller keys the declarations and file contents separately.
func (b Build) TestInputs(dir, tag string, log *TestLog, variants ...map[string][]byte) ([32]byte, error) {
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
	flags := [2][]string{b.TestFlags(env, ""), b.TestFlags(env, tag)}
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
	// With -trimpath, build info omits -ldflags. A cached rejection
	// for a global set by -X must follow the effective linker pattern.
	// Hash only the affected names, never the assigned values.
	var linked []string
	if !Installed {
		linked = linkerVars()
	}
	toolchain, err := b.goCommand(dir, "env", "-json", "GOROOT", "GOWORK")
	if err != nil {
		return zero, err
	}
	if err := json.NewEncoder(h).Encode([]any{runtime.Version(), toolchain, settings(), linked, env, keyFlags, keyOverlay, b.Fuzz, b.CoverMode}); err != nil {
		return zero, err
	}
	// Ordinary test binaries omit VCS stamping. A standalone
	// go list -test can otherwise require a working VCS.
	list := func(f []string) ([]byte, error) {
		args := append([]string{"list", "-test", "-deps", "-export", "-buildvcs=false"}, f...)
		args = append(args, "-json=ImportPath,BuildID,Dir,Root,Module,DefaultGODEBUG,"+
			"GoFiles,CgoFiles,CFiles,CXXFiles,MFiles,HFiles,FFiles,SFiles,"+
			"SwigFiles,SwigCXXFiles,SysoFiles,"+
			"EmbedFiles,EmbedPatterns,TestEmbedPatterns,XTestEmbedPatterns,Standard", ".")
		return b.goCommand(dir, args...)
	}
	var lists [2][]byte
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
	seen := map[string]bool{}
	seenPatterns := map[[2]string]bool{}
	var hostRoot string
	child := false
	// Go ignores test log entries outside the host root. A local
	// replacement can gain its first tagged source even when both
	// builds originally selected exactly the same files.
	checkRoot := func(path string) {
		if log != nil && child && path != "" {
			rel, err := filepath.Rel(hostRoot, path)
			if hostRoot == "" || err != nil || !filepath.IsLocal(rel) {
				log.Incomplete = true
			}
		}
	}
	// Let Go's separate result cache observe files and directory
	// entries that may be visible only in the tagged build.
	record := func(path string) {
		if log == nil {
			return
		}
		if repl, ok := overlay[path]; ok {
			checkRoot(repl)
			path = repl
		}
		if path != "" && !seen[path] {
			seen[path] = true
			log.Observe(path)
		}
	}
	// Process both ordinary graphs before resolving edits. The go test
	// log needs these inputs even if a relative edit is ambiguous.
	add := func(data []byte, edits map[string][]byte) ([]inputPackage, error) {
		pending := maps.Clone(edits)
		packages, err := inputGraph(data)
		if err != nil {
			return nil, err
		}
		for _, p := range packages {
			if p.BuildID == "" && p.ImportPath != "unsafe" && len(p.GoFiles)+len(p.CgoFiles) > 0 {
				return nil, fmt.Errorf("missing build ID for %s", p.ImportPath)
			}
			if p.Standard {
				continue
			}
			if !p.Module.versioned() {
				checkRoot(p.Dir)
			}
			record(p.Dir)
			if log != nil && !log.Incomplete {
				for _, group := range [][]string{p.EmbedPatterns, p.TestEmbedPatterns, p.XTestEmbedPatterns} {
					for _, pattern := range group {
						key := [2]string{p.Dir, pattern}
						if seenPatterns[key] {
							continue
						}
						seenPatterns[key] = true
						if child && recordEmbedDirs(p.Dir, pattern, record) != nil {
							log.Incomplete = true
						}
					}
				}
			}
			// The -test graph includes internal and external test sources
			// in the GoFiles and EmbedFiles of their respective packages.
			for i, group := range [][]string{p.GoFiles, p.CgoFiles, p.CFiles, p.CXXFiles, p.MFiles, p.HFiles, p.FFiles, p.SFiles, p.SwigFiles, p.SwigCXXFiles, p.SysoFiles, p.EmbedFiles} {
				for _, path := range group {
					if !filepath.IsAbs(path) {
						path = filepath.Join(p.Dir, path)
					}
					if i < 2 {
						delete(pending, path)
					}
					// Go hashes the immediate children of an opened
					// directory. Record each ancestor of nested assets
					// so adding a sibling invalidates the result too.
					if rel, err := filepath.Rel(p.Dir, path); err == nil && filepath.IsLocal(rel) {
						for d := filepath.Dir(rel); d != "."; d = filepath.Dir(d) {
							record(filepath.Join(p.Dir, d))
						}
					}
					record(path)
				}
			}
		}
		if len(pending) > 0 {
			return nil, fmt.Errorf("edited files absent from the analysis build")
		}
		h.Write(data)
		h.Write([]byte{0})
		return packages, nil
	}
	base, err := add(lists[0], nil)
	if err != nil {
		return zero, err
	}
	child = true
	for _, p := range base {
		if p.Dir == dir {
			hostRoot = p.Root
			break
		}
	}
	if log != nil {
		// A manifest edit can select new child sources without touching
		// either the host binary or the previously selected files.
		var paths struct{ GOWORK string }
		if err := json.Unmarshal(toolchain, &paths); err != nil {
			return zero, err
		}
		if path, _ := flagValue(flags[0], "overlay"); path != "" {
			checkRoot(path)
			log.Observe(path) // Go reads the manifest itself outside the overlay.
		}
		if path, _ := flagValue(flags[0], "modfile"); path != "" {
			checkRoot(path)
			record(path)
		} else if hostRoot != "" {
			record(filepath.Join(hostRoot, "go.mod"))
		}
		if path := paths.GOWORK; path != "" && path != "off" {
			checkRoot(path)
			record(path)
		}
	}
	if _, err := add(lists[1], nil); err != nil {
		return zero, err
	}
	// Keep staging paths out of the key. Go reports the logical file
	// names and build IDs used by the edited dependency graph.
	for _, variant := range variants {
		edits, err := variantPaths(base, variant)
		if err != nil {
			return zero, err
		}
		data, err := listVariantInputs(overlay, edits, func(path string) ([]byte, error) {
			return list(append(flags[0], "-overlay="+path))
		})
		if err != nil {
			return zero, err
		}
		if _, err := add(data, edits); err != nil {
			return zero, err
		}
	}
	return [32]byte(h.Sum(nil)), nil
}

// EmbedFiles omits empty directories. The first file in one of
// them can change the set of matches without changing any ancestor
// entry that Go hashes. Start at the fixed prefix of each new pattern
// so a wildcard can also acquire matches in a previously empty tree.
func recordEmbedDirs(dir, pattern string, record func(string)) error {
	pattern = strings.TrimPrefix(pattern, "all:")
	if i := strings.IndexAny(pattern, `*?[\`); i >= 0 {
		pattern = pattern[:strings.LastIndexByte(pattern[:i], '/')+1]
	}
	root := filepath.Join(dir, filepath.FromSlash(pattern))
	return filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", ".hg", ".bzr", ".svn":
				return filepath.SkipDir
			}
			record(path)
		}
		return nil
	})
}

type inputModule struct {
	Version string
	Replace *inputModule
}

func (m *inputModule) versioned() bool {
	if m != nil && m.Replace != nil {
		m = m.Replace
	}
	return m != nil && m.Version != ""
}

type inputPackage struct {
	Module                                               *inputModule
	EmbedPatterns, TestEmbedPatterns, XTestEmbedPatterns []string
	ImportPath, BuildID, Dir, Root                       string
	Standard                                             bool
	GoFiles, CgoFiles                                    []string
	CFiles, CXXFiles, MFiles, HFiles, FFiles, SFiles     []string
	SwigFiles, SwigCXXFiles, SysoFiles, EmbedFiles       []string
}

func inputGraph(data []byte) ([]inputPackage, error) {
	packages, err := readList[inputPackage](data)
	if err == nil && len(packages) == 0 {
		return nil, fmt.Errorf("empty test dependency graph")
	}
	return packages, err
}

// A relative overlay is rooted at the setup, which can live in an
// imported package. Only cache a binary when the analysis graph gives
// a unique package directory for the edit. The builder can still
// compile ambiguous edits separately in each package.
func variantPaths(packages []inputPackage, edits map[string][]byte) (map[string][]byte, error) {
	var anchor string
	relative := false
	for name := range edits {
		if !filepath.IsAbs(name) {
			relative = true
			if filepath.Base(name) == name && (anchor == "" || name < anchor) {
				anchor = name
			}
		}
	}
	if !relative {
		return edits, nil
	}
	if anchor == "" {
		return nil, fmt.Errorf("overlay has no file in the setup directory")
	}
	var dir string
	for _, p := range packages {
		if p.Standard || p.Dir == "" {
			continue
		}
		for _, file := range p.GoFiles {
			if file != anchor && file != filepath.Join(p.Dir, anchor) {
				continue
			}
			if dir != "" && dir != p.Dir {
				return nil, fmt.Errorf("ambiguous overlay file %s", anchor)
			}
			dir = p.Dir
		}
	}
	if dir == "" {
		return nil, fmt.Errorf("overlay file %s absent from analysis", anchor)
	}
	out := make(map[string][]byte, len(edits))
	for name, data := range edits {
		if !filepath.IsAbs(name) {
			name = filepath.Join(dir, name)
		}
		if _, dup := out[name]; dup {
			return nil, fmt.Errorf("duplicate overlay file %s", name)
		}
		out[name] = data
	}
	return out, nil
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

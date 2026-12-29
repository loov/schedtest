package schedtest

import (
	"fmt"
	"path/filepath"
	"strings"
	"sync"

	"github.com/loov/schedtest/internal/gosource"
	"golang.org/x/tools/go/ssa"
)

// The generated lookup has already resolved line directives, variants
// and anonymous functions. Its physical address identifies one setup
// even when several functions have the same reported line.
type compiledRoot struct {
	code           *compiledBlocks
	source         string
	offset, inputs int
	variant        string
	shared         bool
}

// managedGraph contains only source facts. Bind a copy of the analysis
// to each machine before attaching input, limits, storage or observers.
type managedGraph struct {
	root     *ssa.Function
	analysis analysis
}

type graphCache struct {
	packages sync.Map // active file set -> once-loaded SSA package
	graphs   sync.Map // compiledRoot -> once-analyzed graph
}

var directories sync.Map
var unedited graphCache

// A mutation run may try thousands of different source trees. Retain
// only the current edit. Other machines keep their own graph alive.
var edited struct {
	sync.Mutex
	variant string
	cache   *graphCache
}

func cacheFor(variant string, overlay bool) *graphCache {
	if !overlay {
		return &unedited
	}
	edited.Lock()
	defer edited.Unlock()
	if edited.cache == nil || edited.variant != variant {
		edited.variant = variant
		edited.cache = new(graphCache)
	}
	return edited.cache
}

func (key compiledRoot) graph(cfg ModelConfig) (*managedGraph, error) {
	cache := cacheFor(key.variant, len(cfg.Overlay) > 0)
	get, ok := cache.graphs.Load(key)
	if !ok {
		get, _ = cache.graphs.LoadOrStore(key, sync.OnceValues(func() (*managedGraph, error) {
			return cache.analyze(key, cfg)
		}))
	}
	return get.(func() (*managedGraph, error))()
}

func (cache *graphCache) analyze(key compiledRoot, cfg ModelConfig) (*managedGraph, error) {
	source := key.source
	if !filepath.IsAbs(source) {
		meta, err := gosource.Resolve(startDir, trimmedPackage(source))
		if err != nil {
			return nil, fmt.Errorf("model: locating %s: %w", source, err)
		}
		source = filepath.Join(meta.Dir, filepath.Base(source))
	}
	pkg, err := cache.load(source, cfg.Overlay)
	if err != nil {
		return nil, err
	}
	root := scenarioAt(pkg, source, key.offset)
	// A stale binary can point at a declaration with a different shape.
	if root == nil || len(root.Params) != key.inputs+1 || !scenarioPointer(root.Params[0].Type()) ||
		root.Signature.Variadic() || root.Signature.Results().Len() != 0 || root.Signature.TypeParams().Len() != 0 {
		return nil, fmt.Errorf("model: cannot locate scenario at %s (check that the test binary matches the source)", source)
	}
	if err := checkSetupBindings(root); err != nil {
		return nil, err
	}
	a, err := analyzeSource(root, cfg)
	if err != nil {
		return nil, err
	}
	a.overlay = overlayLines(filepath.Dir(source), cfg.Overlay)
	return &managedGraph{root: root, analysis: a}, nil
}

func (cache *graphCache) load(source string, overlay map[string][]byte) (*ssa.Package, error) {
	dir := filepath.Dir(source)
	list, ok := directories.Load(dir)
	if !ok {
		list, _ = directories.LoadOrStore(dir, sync.OnceValues(func() (gosource.Package, error) { return gosource.List(dir) }))
	}
	meta, err := list.(func() (gosource.Package, error))()
	if err != nil {
		return nil, err
	}
	paths, err := meta.BinaryFiles(filepath.Base(source))
	if err != nil {
		return nil, fmt.Errorf("model: %w", err)
	}
	key := strings.Join(paths, "\x00")
	load, ok := cache.packages.Load(key)
	if !ok {
		load, _ = cache.packages.LoadOrStore(key, sync.OnceValues(func() (*ssa.Package, error) {
			pkg, err := loadOverlay(meta, paths, overlay)
			// Only the unedited program lives as long as the test process.
			if err == nil && len(overlay) == 0 {
				scopes := newScopes(pkg.Prog)
				scopes.offsets = scenarioOffsets(pkg)
				programScopes.Store(pkg.Prog, scopes)
			}
			return pkg, err
		}))
	}
	return load.(func() (*ssa.Package, error))()
}

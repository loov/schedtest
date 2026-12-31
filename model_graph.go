package schedtest

import (
	"fmt"
	"path/filepath"
	"strings"
	"sync"

	"github.com/loov/schedtest/internal/gosource"
	"github.com/loov/schedtest/internal/search"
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
}

// A source graph owns all programs compiled from it. Dropping an edited
// graph releases its code once the last machine using it is gone.
type managedGraph struct {
	root     *ssa.Function
	analysis analysis
	programs onceCache[programKey, *compiledProgram]
}

// A block table binds already analyzed code. Only source identity and
// the memory model affect which graph to analyze.
type graphKey struct {
	site    scenarioOffset
	variant string
	shared  bool
}

type scenarioPackage struct {
	sites map[scenarioOffset]*ssa.Function
	lines map[string][]string
}

// A load can return an error or panic with a model limitation. Publish
// the same outcome to every caller without storing the loader closure.
type onceCache[K comparable, V any] struct {
	entries sync.Map // K -> *loadResult[V]
}

type loadResult[V any] struct {
	once    sync.Once
	value   V
	err     error
	failure any
}

func (c *onceCache[K, V]) get(key K, load func() (V, error)) (V, error) {
	entry, ok := c.entries.Load(key)
	if !ok {
		entry, _ = c.entries.LoadOrStore(key, new(loadResult[V]))
	}
	r := entry.(*loadResult[V])
	r.once.Do(func() {
		defer func() { r.failure = recover() }()
		r.value, r.err = load()
	})
	if r.failure != nil {
		panic(r.failure)
	}
	return r.value, r.err
}

type graphCache struct {
	packages onceCache[string, *scenarioPackage]
	graphs   onceCache[graphKey, *managedGraph]
}

// Both layouts model the host's source. The child tag selects the
// generated test harness and must stay out of managed reanalysis.
var scenarioBuild = gosource.TestHost(boundaryTag)
var directories onceCache[string, gosource.Package]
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

func (r compiledRoot) graph(cfg ModelConfig) (*managedGraph, error) {
	cache := cacheFor(r.variant, len(cfg.Overlay) > 0)
	key := graphKey{scenarioOffset{r.source, r.offset}, r.variant, cfg.SharedMemory}
	graph, err := cache.graphs.get(key, func() (*managedGraph, error) {
		return cache.analyze(key.site, cfg)
	})
	if err != nil {
		return nil, err
	}
	// The caller's expected signature must also match on a cache hit.
	if len(graph.root.Params) != r.inputs+1 {
		return nil, staleScenario(r.source)
	}
	return graph, nil
}

func staleScenario(source string) error {
	return fmt.Errorf("model: cannot locate scenario at %s (check that the test binary matches the source)", source)
}

func (cache *graphCache) analyze(site scenarioOffset, cfg ModelConfig) (*managedGraph, error) {
	source := site.file
	if !filepath.IsAbs(source) {
		meta, err := scenarioBuild.Resolve(search.StartDir, trimmedPackage(source))
		if err != nil {
			return nil, fmt.Errorf("model: locating %s: %w", source, err)
		}
		source = filepath.Join(meta.Dir, filepath.Base(source))
	}
	pkg, err := cache.load(source, cfg.Overlay)
	if err != nil {
		return nil, err
	}
	root := pkg.sites[scenarioOffset{source, site.offset}]
	// A stale binary can point at a declaration with a different shape.
	if root == nil || len(root.Params) == 0 || !scenarioPointer(root.Params[0].Type()) ||
		root.Signature.Variadic() || root.Signature.Results().Len() != 0 || root.Signature.TypeParams().Len() != 0 {
		return nil, staleScenario(source)
	}
	if err := checkSetupBindings(root); err != nil {
		return nil, err
	}
	a, err := analyzeSource(root, cfg)
	if err != nil {
		return nil, err
	}
	a.overlay = pkg.lines
	return &managedGraph{root: root, analysis: a}, nil
}

func (cache *graphCache) load(source string, overlay map[string][]byte) (*scenarioPackage, error) {
	dir := filepath.Dir(source)
	meta, err := directories.get(dir, func() (gosource.Package, error) { return scenarioBuild.List(dir) })
	if err != nil {
		return nil, err
	}
	paths, err := meta.BinaryFiles(filepath.Base(source))
	if err != nil {
		return nil, fmt.Errorf("model: %w", err)
	}
	return cache.packages.get(strings.Join(paths, "\x00"), func() (*scenarioPackage, error) {
		pkg, err := loadOverlay(meta, paths, overlay)
		if err != nil {
			return nil, err
		}
		// Edited packages must be collectible when their cache expires.
		if len(overlay) == 0 {
			programScopes.Store(pkg.Prog, newScopes(pkg.Prog))
		}
		return &scenarioPackage{sites: scenarioOffsets(pkg), lines: overlayLines(dir, overlay)}, nil
	})
}

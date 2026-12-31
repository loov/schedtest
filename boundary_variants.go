package schedtest

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"maps"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
)

type variantOwner struct {
	file string
	line int
}

type sourceVariant struct {
	owners []variantOwner
	id     string
	config ModelConfig
}

// The default machine and its SharedMemory layout already ship together.
// Mode selects a view of either layout after compilation.
func sourceConfig(cfg ModelConfig) (sourceVariant, error) {
	// The variant ID treats nil and empty collections identically.
	// Keep that property when testing whether a setup can reuse the
	// ordinary compilation after discarding unused declarations.
	source := ModelConfig{SharedMemory: cfg.SharedMemory, FreshGlobals: cfg.FreshGlobals}
	if len(cfg.Replace) > 0 {
		source.Replace = cfg.Replace
	}
	if len(cfg.Pools) > 0 {
		source.Pools = cfg.Pools
	}
	cfg.FreshGlobals, cfg.Pools = false, nil
	source.Reject = sortedNames(cfg.Reject)
	source.Yield = sortedNames(cfg.Yield)
	source.Sentinels = sortedNames(cfg.Sentinels)
	cfg.Reject, cfg.Yield, cfg.Sentinels = nil, nil, nil
	// These affect the runtime budget and storage, not the call graph.
	cfg.Goroutines, cfg.MaxCallDepth, cfg.MaxInstructions, cfg.MaxHeapWords, cfg.ReusePools = 0, 0, 0, 0, false
	mode := cfg.Mode
	overlay := cfg.Overlay
	cfg.Mode, cfg.SharedMemory, cfg.Overlay, cfg.Replace = 0, false, nil, nil
	if mode > ModelCompare || !reflect.ValueOf(cfg).IsZero() {
		return sourceVariant{}, fmt.Errorf("schedtest: Run supports only runtime limits, ReusePools, SharedMemory and Mode with ModelOptimized, ModelReference or ModelCompare, plus declared Overlay, Replace, Reject, Yield, Sentinels, FreshGlobals and Pools variants")
	}
	if !source.FreshGlobals && len(source.Pools) == 0 && len(overlay) == 0 && len(source.Replace) == 0 && len(source.Reject) == 0 && len(source.Yield) == 0 && len(source.Sentinels) == 0 {
		return sourceVariant{}, nil
	}
	if len(overlay) > 0 {
		source.Overlay = make(map[string][]byte, len(overlay))
		for name, data := range overlay {
			// The setup may be imported. Resolve relative names only
			// after its package is known.
			path := filepath.Clean(name)
			if _, dup := source.Overlay[path]; dup {
				return sourceVariant{}, fmt.Errorf("schedtest: duplicate overlay for %s", path)
			}
			source.Overlay[path] = data
		}
	}
	// Length prefixes distinguish arbitrary file bytes, names and map
	// boundaries. Config maps can arrive in any iteration order.
	h := sha256.New()
	put := func(data []byte) {
		var size [8]byte
		binary.LittleEndian.PutUint64(size[:], uint64(len(data)))
		h.Write(size[:])
		h.Write(data)
	}
	fmt.Fprintf(h, "%t/%t/%d/%d/%d/%d/%d/%d/", source.SharedMemory, source.FreshGlobals, len(source.Pools), len(source.Overlay), len(source.Replace), len(source.Reject), len(source.Yield), len(source.Sentinels))
	for _, path := range slices.Sorted(maps.Keys(source.Overlay)) {
		put([]byte(path))
		put(source.Overlay[path])
	}
	for _, names := range []map[string]string{source.Replace, source.Pools} {
		for _, key := range slices.Sorted(maps.Keys(names)) {
			put([]byte(key))
			put([]byte(names[key]))
		}
	}
	for _, names := range [][]string{source.Reject, source.Yield, source.Sentinels} {
		for _, name := range names {
			put([]byte(name))
		}
	}
	return sourceVariant{id: fmt.Sprintf("%x", h.Sum(nil)), config: source}, nil
}

func sortedNames(names []string) []string {
	if len(names) == 0 {
		return nil
	}
	names = slices.Clone(names)
	slices.Sort(names)
	return slices.Compact(names)
}

// freeze detaches the remaining caller-owned data before a declaration
// or a replay binding outlives the call. sourceConfig already copied the
// name lists and built the overlay map. ID-only lookups need no copies
// of the file contents.
func (v *sourceVariant) freeze() {
	v.config.Replace = maps.Clone(v.config.Replace)
	v.config.Pools = maps.Clone(v.config.Pools)
	for path, data := range v.config.Overlay {
		v.config.Overlay[path] = bytes.Clone(data)
	}
}

type sourceVariants []sourceVariant

func declaredSources(configs []ModelConfig) (sourceVariants, error) {
	var all sourceVariants
	for i, cfg := range configs {
		v, err := sourceConfig(cfg)
		if err != nil {
			return nil, fmt.Errorf("config %d: %w", i, err)
		}
		if v.id == "" {
			continue
		}
		all = append(all, v)
	}
	return all.declarations(), nil
}

// Keep one private copy of each variant in a stable order for the cache.
func (all sourceVariants) declarations() sourceVariants {
	slices.SortFunc(all, func(a, b sourceVariant) int { return strings.Compare(a.id, b.id) })
	all = slices.CompactFunc(all, func(a, b sourceVariant) bool { return a.id == b.id })
	for i := range all {
		all[i].freeze()
	}
	return all
}

func (all sourceVariants) key() string {
	if len(all) == 0 {
		return ""
	}
	h := sha256.New()
	for _, v := range all {
		h.Write([]byte(v.id))
		for _, owner := range v.owners {
			fmt.Fprintf(h, "/%q:%d/", owner.file, owner.line)
		}
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}

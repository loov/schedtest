package schedtest

import (
	"cmp"
	"errors"
	"fmt"
	"go/ast"
	"go/types"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/loov/schedtest/internal/gosource"
	"golang.org/x/tools/go/ssa"
)

// Inspect the declaration before loading the dependency as a root.
// Export data has signatures even when SSA has no body or parameters.
// A named generic function fails checkSetupForm before site lookup.
func importedSetup(sig *types.Signature) bool {
	return sig.Recv() == nil && sig.TypeParams().Len() == 0 &&
		sig.Params().Len() > 0 && scenarioPointer(sig.Params().At(0).Type()) && setupSignature(sig)
}

// The loader builds dependency bodies lazily. Find literals in the
// existing type information before SSA discards it, so a factory or
// package initializer need not export a named setup.
type literalImports map[*types.Package]bool

func (imports literalImports) record(pkg *types.Package, info *types.Info) {
	for expr, tv := range info.Types {
		if _, ok := expr.(*ast.FuncLit); ok && importedSetup(tv.Type.(*types.Signature)) {
			imports[pkg] = true
			return
		}
	}
}

// Collect setups from same-module sources already loaded for
// analysis. The internal and external test packages can share imports.
func (literals literalImports) writeImports(host *ssa.Package, meta gosource.Package, dir string, files map[string]string, sources sourceVariants, seen map[string]bool) error {
	if meta.Module == nil {
		return nil
	}
	paths := map[string]bool{}
	for _, dep := range host.Prog.AllPackages() {
		path := dep.Pkg.Path()
		local := path == meta.Module.Path || strings.HasPrefix(path, meta.Module.Path+"/")
		if dep == host || path == meta.ImportPath || seen[path] || !local {
			continue
		}
		if literals[dep.Pkg] {
			paths[path] = true
			continue
		}
		for _, member := range dep.Members {
			fn, ok := member.(*ssa.Function)
			if ok && fn.Pos().IsValid() && importedSetup(fn.Signature) {
				paths[path] = true
				break
			}
		}
	}
	for _, path := range slices.Sorted(maps.Keys(paths)) {
		dep, err := meta.Build.Resolve(meta.Dir, path)
		if err != nil {
			return err
		}
		if dep.Module == nil || dep.Module.Path != meta.Module.Path || len(dep.GoFiles) == 0 {
			continue
		}
		seen[path] = true
		if err := writeImport(host, meta, dep, dir, files, sources); err != nil {
			return err
		}
	}
	return nil
}

// Analyze a dependency as its own root, excluding its tests. The
// registration and block code live in the host test package. Managed
// frames need no references to private declarations in the dependency.
func writeImport(host *ssa.Package, meta, dep gosource.Package, dir string, files map[string]string, sources sourceVariants) error {
	paths, err := dep.Files(dep.GoFiles[0], false)
	if err != nil {
		return err
	}
	inputs := sources.overlayInputs()
	pkg, err := loadOverlayFiles(dep, paths, nil, inputs, nil)
	if err != nil {
		return err
	}
	roots := setupRoots(pkg)
	if len(roots) == 0 {
		return nil
	}
	slices.SortFunc(roots, func(a, b *ssa.Function) int { return cmp.Compare(a.Pos(), b.Pos()) })
	shapes := frameShapes{}
	var registrations []byte
	for _, source := range append(sourceVariants{{}}, sources...) {
		selected := source.selectRoots(dep, roots)
		if len(selected) == 0 {
			continue
		}
		var variant *variantBuild
		if source.id != "" {
			variant = loadVariant(pkg, dep, paths, source, inputs)
		}
		for _, fn := range selected {
			pos := pkg.Prog.Fset.Position(fn.Pos())
			file := filepath.Join(dep.ImportPath, filepath.Base(pos.Filename))
			register := func(shared bool) {
				offset, _, err := shapes.add(fn, variant, shared)
				reason := ""
				if err != nil {
					reason = err.Error()
				}
				registrations = fmt.Appendf(registrations, "\nfunc init(){st.RegisterSSAImport(%q,%q,%q,%d,%t,%d,%d,%t,%t,%q,%t)}\n", source.id, file, pos.Filename, pos.Line, fn.Parent() != nil, offset, len(fn.Params)-1, historyArgs(fn) != nil, shared, reason, errors.As(err, new(Limitation)))
			}
			register(source.config.SharedMemory)
			if variant == nil {
				register(true)
			}
		}
	}
	src := append(shapes.source(registrationPackage(host)), registrations...)
	return writeMachineFile(host, meta, dir, files, src)
}

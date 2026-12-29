package schedtest

import (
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
func (literals literalImports) writeImports(c *packageCompiler, sources sourceVariants, seen map[string]bool) error {
	meta, host := c.meta, c.host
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
		if err := c.writeImport(dep, sources); err != nil {
			return err
		}
	}
	return nil
}

// Analyze a dependency as its own root, excluding its tests. The
// lookup and block code live in the host test package. Managed
// frames need no references to private declarations in the dependency.
func (c *packageCompiler) writeImport(dep gosource.Package, sources sourceVariants) error {
	paths, err := dep.Files(dep.GoFiles[0], false)
	if err != nil {
		return err
	}
	inputs := sources.overlayInputs()
	pkg, err := loadOverlayFiles(dep, paths, nil, inputs, nil)
	if err != nil {
		return err
	}
	return c.compilePackage(pkg, dep, paths, sources, inputs)
}

// A trimmed build normally reuses a package across checkouts. A line
// directive outside the package keeps an absolute filename in the
// runtime's position table. Include the directory in Go's build key
// for that import so the position agrees with the current lookup.
func (l *testLinker) includeImportDir(meta gosource.Package, roots []*ssa.Function) error {
	for _, root := range roots {
		if filepath.IsAbs(setupPosition(meta.ImportPath, root).reported.path) {
			name := fmt.Sprintf("zz_schedtest_path%d.go", len(l.files))
			src := fmt.Sprintf("// Source directory %q\npackage %s\n", meta.Dir, meta.Name)
			return l.addFile(meta.Dir, name, []byte(src))
		}
	}
	return nil
}

//go:build schedtest_compiledonly && !schedtest_ssa

package schedtest

import (
	"cmp"
	"context"
	"fmt"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
)

// TestVariant limits a source configuration to a setup or to the
// literals in its enclosing function. Only the audit host needs this
// selection. RunTestWithVariants keeps the whole package available.
type TestVariant struct {
	Owner  any
	Config ModelConfig
}

// CompiledTestBinary builds the model test suite in one package. The
// caller owns the temporary directory and runs the binary with the
// original testing flags. Only the compiled-only audit host has this API.
func CompiledTestBinary(ctx context.Context, dir string, variants []TestVariant) (string, error) {
	configs := make([]ModelConfig, len(variants))
	owners := map[string][]variantOwner{}
	for i, v := range variants {
		configs[i] = v.Config
		src, err := sourceConfig(v.Config)
		if err != nil {
			return "", err
		}
		value := reflect.ValueOf(v.Owner)
		if value.Kind() != reflect.Func || value.IsNil() {
			return "", fmt.Errorf("test variant %d: missing owner", i)
		}
		fn := runtime.FuncForPC(value.Pointer())
		if err := checkSetupForm(fn); err != nil {
			return "", err
		}
		file, line := fn.FileLine(fn.Entry())
		owners[src.id] = append(owners[src.id], variantOwner{filepath.Clean(file), line})
	}
	sources, err := declaredSources(configs)
	if err != nil {
		return "", err
	}
	for i, v := range sources {
		sites := owners[v.id]
		slices.SortFunc(sites, func(x, y variantOwner) int { return cmp.Or(cmp.Compare(x.file, y.file), cmp.Compare(x.line, y.line)) })
		sources[i].owners = slices.Compact(sites)
	}
	return packageBinary(ctx, dir, sources, func(...any) {})
}

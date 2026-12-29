//go:build !schedtest_ssa

package schedtest

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"time"

	"github.com/loov/schedtest/internal/command"
	"github.com/loov/schedtest/internal/gosource"
	"github.com/loov/schedtest/internal/proctree"
)

// TestVariant limits a source configuration to a setup or to the
// literals in its enclosing function. Only the package host needs this
// selection. RunWithVariants keeps the whole package available.
type TestVariant struct {
	Owner  any
	Config ModelConfig
}

// CompiledTestMain runs the selected tests in one compiled binary.
// Call it from TestMain in a file with the !schedtest_ssa build
// constraint. The child omits that file and runs the Go testing driver.
// Use this boundary for a package of model tests or a fuzz target that
// needs one compilation for all its inputs.
func CompiledTestMain(variants []TestVariant) {
	if err := runCompiledTests(variants); err != nil {
		if exit, ok := errors.AsType[*exec.ExitError](err); ok && exit.ExitCode() > 0 {
			os.Exit(exit.ExitCode())
		}
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(0)
}

func runCompiledTests(variants []TestVariant) error {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	dir, err := os.MkdirTemp("", "schedtest-model-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	bin, err := packageTestBinary(ctx, dir, variants)
	if err != nil {
		return fmt.Errorf("schedtest: building compiled tests: %v", err)
	}
	return proctree.RunBinary(ctx, func() *exec.Cmd {
		cmd := exec.CommandContext(ctx, bin, os.Args[1:]...)
		cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
		// The package host consumes the CLI environment at startup.
		// Its original arguments already contain the request marker.
		if req := command.Current; req.Reports != "" {
			cmd.Env = req.Environ(cmd.Environ())
		}
		cmd.WaitDelay = time.Second
		return cmd
	})
}

func packageTestBinary(ctx context.Context, dir string, variants []TestVariant) (string, error) {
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
	b := gosource.Build{Context: ctx, Fuzz: packageFlag(os.Args[1:], "test.fuzz") != ""}
	return loadOrBuildChild(b, dir, sources, func(...any) {})
}

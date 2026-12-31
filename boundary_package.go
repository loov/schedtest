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
	"strings"
	"testing"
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
// The child receives the original test arguments, including coverage
// and profiling flags. Go does not pass the -coverpkg selection to the
// test binary, so use ordinary package coverage here. Use this boundary
// for a package of model tests or a fuzz target that needs one compilation
// for all its inputs.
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
	// Go writes a manifest for -coverpkg matches. It can omit packages
	// linked into this binary, and the original patterns (including any
	// overrides of GOFLAGS) are unavailable. A child built with -cover
	// alone would silently measure a different package.
	if dir := command.PackageFlag(os.Args[1:], "test.gocoverdir"); dir != "" && testing.CoverMode() != "" {
		if _, err := os.Stat(filepath.Join(dir, "metafiles.txt")); err == nil {
			return errors.New("schedtest: CompiledTestMain does not support -coverpkg, use -cover for package coverage")
		} else if !os.IsNotExist(err) {
			return err
		}
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	dir, err := os.MkdirTemp("", "schedtest-model-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	// This host never calls testing.M.Run, so only the child has an
	// active test log. Add the build inputs after it closes the log.
	log := command.PackageFlag(os.Args[1:], "test.testlogfile")
	// The testing driver returns before opening the log in list mode.
	if command.PackageFlag(os.Args[1:], "test.list") != "" {
		log = ""
	}
	var entries strings.Builder
	var inputs *gosource.TestLog
	if log != "" {
		inputs = &gosource.TestLog{Observe: func(path string) {
			fmt.Fprintln(&entries, "open", path)
		}}
	}
	bin, err := packageTestBinary(ctx, dir, variants, inputs)
	if err != nil {
		return fmt.Errorf("schedtest: building compiled tests: %v", err)
	}
	err = proctree.RunBinary(ctx, func() *exec.Cmd {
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
	if err != nil || log == "" {
		return err
	}
	if inputs.Incomplete {
		// The driver skips an empty test log. A partial log could
		// reuse a pass after a dependency of the edit changed.
		return os.Truncate(log, 0)
	}
	f, err := os.OpenFile(log, os.O_APPEND|os.O_WRONLY, 0) //nolint:forbidigo // Closed testing log, not source.
	if err != nil {
		return err
	}
	_, err = f.WriteString(entries.String())
	return errors.Join(err, f.Close())
}

func packageTestBinary(ctx context.Context, dir string, variants []TestVariant, inputs *gosource.TestLog) (string, error) {
	var sources sourceVariants
	owners := map[string][]variantOwner{}
	for i, v := range variants {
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
		if src.id != "" {
			sources = append(sources, src)
			file, line := fn.FileLine(fn.Entry())
			owners[src.id] = append(owners[src.id], variantOwner{filepath.Clean(file), line})
		}
	}
	sources = sources.declarations()
	for i, v := range sources {
		sites := owners[v.id]
		slices.SortFunc(sites, func(x, y variantOwner) int { return cmp.Or(cmp.Compare(x.file, y.file), cmp.Compare(x.line, y.line)) })
		sources[i].owners = slices.Compact(sites)
	}
	b := gosource.Build{
		Context:   ctx,
		Fuzz:      command.PackageFlag(os.Args[1:], "test.fuzz") != "",
		CoverMode: testing.CoverMode(),
	}
	return loadOrBuildChild(b, dir, sources, func(...any) {}, inputs)
}

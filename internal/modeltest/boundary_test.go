//go:build schedtest_compiledonly && !schedtest_ssa

package modeltest

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"testing"
	"time"

	"github.com/loov/schedtest"
	"github.com/loov/schedtest/internal/proctree"
)

// All the model tests share one package boundary in the compiled-only
// audit. The child omits this file and uses the ordinary testing driver.
// Run the suite as selected, including negative tests and fuzz seeds.
func TestMain(*testing.M) {
	if err := runCompiledTests(); err != nil {
		if exit, ok := errors.AsType[*exec.ExitError](err); ok && exit.ExitCode() > 0 {
			os.Exit(exit.ExitCode())
		}
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(0)
}

func runCompiledTests() error {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	dir, err := os.MkdirTemp("", "schedtest-model-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	sentinel, err := importedSentinel()
	if err != nil {
		return err
	}
	variants := testVariants{
		{Owner: TestYield, Config: yieldConfig()},
		{Owner: TestFSSentinelAliases, Config: fsSentinels()},
		{Owner: TestImportedSentinel, Config: sentinel},
	}
	variants.configurations()
	variants.programs()
	if err := variants.edits(); err != nil {
		return err
	}
	if err := variants.nativeReplay(); err != nil {
		return err
	}
	bin, err := schedtest.CompiledTestBinary(ctx, dir, variants)
	if err != nil {
		return err
	}
	return proctree.RunBinary(ctx, func() *exec.Cmd {
		cmd := exec.CommandContext(ctx, bin, os.Args[1:]...)
		cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
		cmd.WaitDelay = time.Second
		return cmd
	})
}

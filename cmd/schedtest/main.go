// Command schedtest runs Go tests and saves a failing schedule for replay.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/loov/schedtest/internal/command"
	"github.com/loov/schedtest/internal/compiler"
)

// main prints a command failure to standard error and exits with status one.
func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// run dispatches the selected command using a package pattern or saved failure
// file.
func run(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: schedtest explore|profile|explain|replay|minimize [flags] [package or file]")
	}
	mode := args[0]
	flags := flag.NewFlagSet(mode, flag.ContinueOnError)
	filter := flags.String("run", "", "Go test name pattern")
	out := flags.String("out", "", "new failure JSON file")
	cpu := flags.String("cpu", "cpu.out", "CPU profile for a single package")
	native := flags.String("native", "", "receiver type to explain")
	compiled := flags.Bool("compiled", false, "compile straight-line model operations in the test overlay")
	overlay := flags.Bool("overlay", true, "generate test plans in a temporary build overlay")
	tests := flags.Bool("tests", true, "include same-package test files when explaining")
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	target := "."
	if flags.NArg() == 1 {
		target = flags.Arg(0)
	} else if flags.NArg() != 0 {
		return errors.New("expected a single package pattern or failure file")
	}
	var replay command.Record
	switch mode {
	case "explain":
		text, err := (compiler.Options{Native: *native, Tests: *tests}).Explain(target, "")
		fmt.Print(text)
		return err
	case "explore", "profile":
		if *out == "" {
			*out = "failure.json"
		}
	case "replay", "minimize":
		if flags.NArg() != 1 {
			return errors.New("expected a failure file")
		}
		if err := read(target, &replay); err != nil {
			return err
		}
		if mode == "minimize" && *out == "" {
			*out = "minimized.json"
		}
		target = replay.Package
		if replay.Test == "" || replay.Schedule == "" || replay.Cause == "" {
			return errors.New("incomplete failure file")
		}
		names := strings.Split(replay.Test, "/")
		for i, n := range names {
			names[i] = "^" + regexp.QuoteMeta(n) + "$"
		}
		*filter = strings.Join(names, "/")
	default:
		return fmt.Errorf("unknown command %q", mode)
	}
	if target == "" || strings.HasPrefix(target, "-") {
		return errors.New("invalid package")
	}
	dir, err := os.MkdirTemp("", "schedtest-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	argv := []string{"test", "-count=1", "-v", "-run", *filter}
	if mode == "profile" {
		if strings.Contains(target, "...") {
			return errors.New("profiling requires one package")
		}
		if _, err := os.Lstat(*cpu); !os.IsNotExist(err) {
			return fmt.Errorf("choose a new CPU profile path with -cpu")
		}
		argv = append(argv, "-cpuprofile", *cpu, "-o", filepath.Join(dir, "profile.test"))
	}
	if *compiled && !*overlay {
		return errors.New("-compiled requires -overlay")
	}
	if *overlay {
		path, err := compiler.TestOverlay(target, dir, *compiled)
		if err != nil {
			return err
		}
		if path != "" {
			argv = append(argv, "-overlay="+path)
		}
	}
	argv = append(argv, target)
	if replay.Schedule != "" {
		argv = append(argv, "-args", "-schedtest.replay="+replay.Schedule)
	}
	cmd := exec.Command("go", argv...)
	cmd.Env = append(os.Environ(), "SCHEDTEST_REPORT_DIR="+dir, "SCHEDTEST_MINIMIZE=0")
	if mode == "minimize" {
		cmd.Env = append(cmd.Env, "SCHEDTEST_MINIMIZE=1")
	}
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	result := cmd.Run()
	if mode == "profile" {
		summary := exec.Command("go", "tool", "pprof", "-top", "-nodecount=12", filepath.Join(dir, "profile.test"), *cpu)
		summary.Stdout = os.Stdout
		summary.Stderr = os.Stderr
		if err := summary.Run(); err != nil && result == nil {
			return err
		}
	}
	if result == nil && replay.Test == "" {
		return nil
	}
	files, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, file := range files {
		if !strings.HasPrefix(file.Name(), "failure-") {
			continue
		}
		var f command.Record
		if err := read(filepath.Join(dir, file.Name()), &f); err != nil {
			return err
		}
		list := exec.Command("go", "list", "-f", "{{.ImportPath}}", ".")
		list.Dir = f.Package
		path, err := list.Output()
		if err != nil {
			return err
		}
		f.Package = strings.TrimSpace(string(path))
		if replay.Test != "" && (f.Test != replay.Test || f.Package != replay.Package || f.Cause != replay.Cause) {
			continue
		}
		if *out != "" {
			dst, err := os.OpenFile(*out, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
			if err != nil {
				return err
			}
			enc := json.NewEncoder(dst)
			enc.SetIndent("", "  ")
			err = enc.Encode(f)
			closeErr := dst.Close()
			if err != nil {
				return err
			}
			if closeErr != nil {
				return closeErr
			}
			fmt.Println("Saved", *out)
		}
		if replay.Test != "" {
			fmt.Println("Reproduced", f.Test, f.Schedule)
		}
		return result
	}
	if replay.Test != "" {
		return fmt.Errorf("expected failure did not reproduce in %s", replay.Test)
	}
	return result
}

// read loads a failure report and translates cause names from older scheduler
// packages.
func read(path string, f *command.Record) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, f); err != nil {
		return err
	}
	// Older reports recorded the package that originally defined these errors.
	switch kind, _, _ := strings.Cut(f.Cause, " "); kind {
	case "scheduler.Violation", "scheduler.Deadlock", "scheduler.Fault":
		f.Cause = "schedtest." + strings.TrimPrefix(f.Cause, "scheduler.")
	}
	return nil
}

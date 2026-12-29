package schedtest

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// go test caches the parent result using its own log of OS calls.
// Repeat the child's observations in the parent, resolving relative
// paths in the child's directory. Never change the parent's working
// directory or append to the testing package's buffered log.
func trackInputs(file, dir string) error {
	data, err := os.ReadFile(file) //nolint:forbidigo // Child build artifact outside the source overlay.
	if err != nil {
		return err
	}
	entries, ok := strings.CutPrefix(string(data), "# test log\n")
	if !ok {
		return fmt.Errorf("unknown Go test log format")
	}
	for entry := range strings.Lines(entries) {
		op, name, ok := strings.Cut(strings.TrimSuffix(entry, "\n"), " ")
		if !ok || name == "" {
			return fmt.Errorf("invalid Go test log entry")
		}
		switch op {
		case "getenv":
			os.LookupEnv(name)
		case "chdir":
			if !filepath.IsAbs(name) {
				return fmt.Errorf("relative directory in Go test log")
			}
			dir = name
			os.Stat(dir)
		case "stat", "open":
			if !filepath.IsAbs(name) {
				name = filepath.Join(dir, name)
			}
			if op == "open" {
				observeFile(name)
			} else {
				os.Stat(name)
			}
		default:
			return fmt.Errorf("unknown Go test log operation %q", op)
		}
	}
	return nil
}

// An open records directory entries and tells Go to distrust very
// recent writes. Avoid special files.
func observeFile(path string) {
	if info, err := os.Stat(path); err == nil && (info.IsDir() || info.Mode().IsRegular()) {
		if f, err := os.Open(path); err == nil { //nolint:forbidigo // The caller resolved any overlay.
			f.Close()
		}
	}
}

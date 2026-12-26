package gosource

import (
	"go/build"
	"os"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/loov/schedtest/internal/command"
)

// LinkerSets reports whether the linker set the string variable name,
// such as example.com/app.version. A standalone binary records only
// the last -ldflags argument, and none under -trimpath.
func LinkerSets(name string) bool { return !Installed && slices.Contains(linkerVars(), name) }

// The test binary starts in its package directory. A test can change
// directories before compiling its scenario.
var testDir, _ = os.Getwd()

// binaryPackage returns the import path of the main package or the
// package under test, even when running an external test package.
func binaryPackage() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return ""
	}
	if testing.Testing() {
		return strings.TrimSuffix(info.Path, ".test")
	}
	return info.Path
}

// BinaryFiles selects files for a scenario in the running binary. An
// imported setup does not include that dependency's test initializers.
func (pkg Package) BinaryFiles(source string) ([]string, error) {
	tests := false
	if testing.Testing() {
		switch path := binaryPackage(); path {
		case "", "command-line-arguments":
			tests = pkg.Dir == testDir
		default:
			tests = pkg.ImportPath == path
		}
	}
	return pkg.Files(source, tests)
}

var linkerVars = sync.OnceValue(func() []string {
	flags := command.Current.Linker
	if len(flags) == 0 {
		for _, s := range settings() {
			if s.Key == "-ldflags" {
				flags = append(flags, LinkFlag(s.Value))
			}
		}
	}
	if len(flags) == 0 {
		return nil
	}
	pkg := binaryPackage()
	// The last matching flag wins, even if it sets no variables.
	for _, flag := range slices.Backward(flags) {
		if linkMatch(flag, pkg, testDir) {
			return flag.Names
		}
	}
	return nil
})

// linkMatch tests the package linked into the executable, which can be
// different from the package declaring a variable named in -X.
func linkMatch(flag command.LinkFlag, pkg, dir string) bool {
	pattern := flag.Pattern
	switch {
	case pattern == "" || pattern == "all":
		return true
	case pattern == "work":
		// An explicit target can belong to a main module even when
		// the package walk skips it, for instance under testdata.
		out, err := (Build{}).goList(dir, "-e", "-json=false", "-f", "{{if .Module}}{{.Module.Main}}{{end}}", pkg)
		return err != nil || strings.TrimSpace(string(out)) == "true"
	case pattern == "tool":
		// Membership depends on the active workspace and its go.mod
		// files. Ask the same go tool that built the package.
		out, err := (Build{}).goList(dir, "-e", "-json=false", "-f", "{{.ImportPath}}", pattern)
		return err != nil || slices.Contains(strings.Fields(string(out)), pkg)
	case flag.Local:
		pattern, pkg = filepath.ToSlash(pattern), filepath.ToSlash(dir)
	case build.IsLocalImport(pattern):
		// A standalone binary lacks the build directory. Keep a possible
		// assignment when we cannot rule out a relative pattern.
		return true
	}
	if pkg == "" || pattern == pkg {
		return true
	}
	if !strings.Contains(pattern, "...") {
		return false
	}
	match := func(pattern string) bool {
		expr := strings.ReplaceAll(regexp.QuoteMeta(markVendor(pattern)), `\.\.\.`, `[^\x00]*`)
		ok, _ := regexp.MatchString("^"+expr+"$", markVendor(pkg))
		return ok
	}
	// A trailing /... also includes the package itself.
	base, tree := strings.CutSuffix(pattern, "/...")
	return match(pattern) || tree && match(base)
}

// A wildcard cannot stand for a vendor directory in a Go package
// pattern. A final element named vendor is a normal package.
func markVendor(path string) string {
	if !strings.Contains(path, "vendor/") {
		return path
	}
	parts := strings.Split(path, "/")
	for i, part := range parts[:len(parts)-1] {
		if part == "vendor" {
			parts[i] = "\x00"
		}
	}
	return strings.Join(parts, "/")
}

// LinkFlag returns the pattern and variables of one -ldflags value. The
// value is a list of flags, which can have quotes around each and a package
// pattern in front of the first.
func LinkFlag(ldflags string) command.LinkFlag {
	var flag command.LinkFlag
	ldflags = strings.TrimSpace(ldflags)
	if !strings.HasPrefix(ldflags, "-") {
		flag.Pattern, ldflags, _ = strings.Cut(ldflags, "=")
		flag.Pattern = strings.TrimSpace(flag.Pattern)
	}
	// The go command could not have linked with a value it cannot split.
	args, _ := splitQuoted(ldflags)
	for i := 0; i < len(args); i++ {
		key, value, joined := strings.Cut(args[i], "=")
		key = strings.TrimPrefix(strings.TrimPrefix(key, "-"), "-")
		if !joined && slices.Contains(linkValues, key) {
			i++
			if i == len(args) {
				break
			}
			value = args[i]
		}
		if key == "X" {
			if name, _, ok := strings.Cut(value, "="); ok {
				flag.Names = append(flag.Names, name)
			}
		}
	}
	return flag
}

// linkValues lists flags that consume the next word, even if it is
// itself spelled -X. TestLinkValues checks the installed linker's help.
var linkValues = strings.Fields(`B D E H I L R T X benchmark benchmarkprofile buildid
 buildmode capturehostobjs cpuprofile debugtextsize debugtramp extar extld
 extldflags fipso funcalign importcfg installsuffix k libgcc linkmode macos
 macsdk memprofile memprofilerate o pluginpath r randlayout strictdups tmpdir`)

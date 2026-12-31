package command

import (
	"flag"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

// ChildFilter restricts each matching alternative to name and keeps
// its subtest filters. Like testing, split at unescaped separators
// outside parentheses and character classes.
func ChildFilter(name, pattern string) (string, error) {
	exact := "^" + regexp.QuoteMeta(name) + "$"
	if !strings.Contains(pattern, "/") {
		return exact, nil
	}
	var matches []string
	var brackets, parens int
	start, slash := 0, -1
	for i := 0; i <= len(pattern); i++ {
		if i < len(pattern) {
			switch pattern[i] {
			case '\\':
				i++
				continue
			case '[':
				brackets++
			case ']':
				brackets = max(0, brackets-1)
			case '(':
				if brackets == 0 {
					parens++
				}
			case ')':
				if brackets == 0 {
					parens--
				}
			case '/':
				if brackets == 0 && parens == 0 && slash < 0 {
					slash = i
				}
			}
			if pattern[i] != '|' || brackets != 0 || parens != 0 {
				continue
			}
		}
		if slash < 0 {
			slash = i
		}
		found, err := regexp.MatchString(RewriteName(pattern[start:slash]), name)
		if err != nil {
			return "", err
		}
		if found {
			matches = append(matches, exact+pattern[slash:i])
		}
		start, slash = i+1, -1
	}
	if len(matches) == 0 {
		return "", fmt.Errorf("schedtest: cannot match %s with filter %q", name, pattern)
	}
	return strings.Join(matches, "|"), nil
}

// RewriteName normalizes a test name or filter component as testing does.
// It replaces spaces with underscores and escapes unprintable runes.
func RewriteName(name string) string {
	var out strings.Builder
	for _, r := range name {
		switch {
		case unicode.IsSpace(r):
			out.WriteByte('_')
		case !strconv.IsPrint(r):
			quoted := strconv.QuoteRune(r)
			out.WriteString(quoted[1 : len(quoted)-1])
		default:
			out.WriteRune(r)
		}
	}
	return out.String()
}

// AppendPackageArgs forwards package flags and positional arguments
// to the child. Keep the original spelling, since a flag may reject
// the result of its own String method. The parent handles testing flags.
func AppendPackageArgs(dst, args []string) ([]string, error) {
	for len(args) > 0 {
		arg := args[0]
		if arg == "--" || arg == "-" || !strings.HasPrefix(arg, "-") {
			dst = append(dst, "--")
			if arg == "--" {
				args = args[1:]
			}
			return append(dst, args...), nil
		}
		key, _, n, err := testArgument(args)
		if err != nil {
			return nil, err
		}
		if !testingFlag(key) {
			dst = append(dst, args[:n]...)
		}
		args = args[n:]
	}
	return dst, nil
}

// A package can register its own flags under test. Only filter the
// driver's private flags and those go test passes on to testing.
func testingFlag(key string) bool {
	name, ok := strings.CutPrefix(key, "test.")
	if !ok {
		return false
	}
	switch name {
	case "fuzzcachedir", "fuzzworker", "gocoverdir", "paniconexit0", "testlogfile":
		return true
	}
	_, known := TestFlags[name]
	return known
}

// Inspect one flag without running the setter of a package flag in the
// host. A detached value can look like another flag.
func testArgument(args []string) (key, value string, n int, err error) {
	key, value, joined := strings.Cut(strings.TrimPrefix(strings.TrimPrefix(args[0], "-"), "-"), "=")
	f := flag.Lookup(key)
	if f == nil {
		return "", "", 0, fmt.Errorf("schedtest: unrecognized parent test flag %q", key)
	}
	b, ok := f.Value.(interface{ IsBoolFlag() bool })
	if joined || ok && b.IsBoolFlag() {
		return key, value, 1, nil
	}
	if len(args) < 2 {
		return "", "", 0, fmt.Errorf("schedtest: missing value for %q", key)
	}
	return key, args[1], 2, nil
}

// PackageFlag returns the last value of name without invoking flag setters.
// TestMain needs it before testing parses the arguments.
func PackageFlag(args []string, name string) string {
	var result string
	for len(args) > 0 && args[0] != "--" && args[0] != "-" && strings.HasPrefix(args[0], "-") {
		key, value, n, err := testArgument(args)
		if err != nil {
			break
		}
		if key == name {
			result = value
		}
		args = args[n:]
	}
	return result
}

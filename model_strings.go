package schedtest

import (
	"go/types"
	"math"
	"math/bits"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/loov/schedtest/internal/modelruntime"
)

// wordFunc computes a register word from the operands, without waiting.
type wordFunc func(v *executor, a words) int64

// maxText bounds the strings that the host builds for a program, which
// could otherwise use up its memory. str checks every result. An operation
// whose result can be much longer than one operand also checks before it
// builds the string.
const maxText = 1 << 26

// checkText fails as a model limitation when what would build a string of
// n bytes on the host.
func checkText(what string, n int64) {
	if n > maxText {
		panic(modelruntime.Limitation(what + " exceeds model allocation limit"))
	}
}

// replace runs strings.Replace after checking the length of its result.
func replace(v *executor, what string, a words, n int) int64 {
	s, old, next := v.text[a[0]], v.text[a[1]], v.text[a[2]]
	if n == 0 {
		return a[0]
	}
	if len(next) <= len(old) {
		return v.str(strings.Replace(s, old, next, n))
	}
	m := int64(strings.Count(s, old))
	if n >= 0 && int64(n) < m {
		m = int64(n)
	}
	checkText(what, int64(len(s))+m*int64(len(next)-len(old)))
	return v.str(strings.Replace(s, old, next, n))
}

// Quote in chunks at rune boundaries when the escapes could exceed maxText.
func quoteText(s string) string {
	if len(s) < maxText/4 {
		return strconv.Quote(s)
	}
	var b strings.Builder
	var buf []byte
	b.WriteByte('"')
	for len(s) != 0 {
		end := len(s)
		for i := range s {
			if i >= 4096 {
				end = i
				break
			}
		}
		buf = strconv.AppendQuote(buf[:0], s[:end])
		checkText("strconv.Quote", int64(b.Len()+len(buf)-1))
		b.Write(buf[1 : len(buf)-1])
		s = s[end:]
	}
	b.WriteByte('"')
	return b.String()
}

// These text functions run on the host. Strings are text IDs.
var stringFunctions = map[string]wordOperation{
	"strconv.Itoa":       {total, func(v *executor, a words) int64 { return v.str(strconv.Itoa(int(a[0]))) }},
	"strconv.FormatBool": {total, func(v *executor, a words) int64 { return v.str(strconv.FormatBool(a[0] != 0)) }},
	"strconv.FormatUint": {partial, func(v *executor, a words) int64 {
		if a[1] < 2 || a[1] > 36 {
			panic(libraryPanic("strconv: illegal AppendInt/FormatInt base"))
		}
		return v.str(strconv.FormatUint(uint64(a[0]), int(a[1])))
	}},
	"strconv.QuoteRune": {total, func(v *executor, a words) int64 { return v.str(strconv.QuoteRune(rune(a[0]))) }},
	"strconv.Quote":     {partial, textMap(quoteText)},
	"unicode/utf8.DecodeRuneInString": {total, func(v *executor, a words) int64 {
		r, n := utf8.DecodeRuneInString(v.text[a[0]])
		return v.pack(int64(r), int64(n))
	}},
	"unicode/utf8.FullRuneInString": {total, func(v *executor, a words) int64 {
		return boolWord(utf8.FullRuneInString(v.text[a[0]]))
	}},
	"unicode.IsSpace": {total, func(_ *executor, a words) int64 { return boolWord(unicode.IsSpace(rune(a[0]))) }},
	"strings.ContainsRune": {total, func(v *executor, a words) int64 {
		return boolWord(strings.ContainsRune(v.text[a[0]], rune(a[1])))
	}},
	"strings.Contains":    {total, textPredicate(strings.Contains)},
	"strings.HasPrefix":   {total, textPredicate(strings.HasPrefix)},
	"strings.HasSuffix":   {total, textPredicate(strings.HasSuffix)},
	"strings.EqualFold":   {total, textPredicate(strings.EqualFold)},
	"strings.ContainsAny": {total, textPredicate(strings.ContainsAny)},
	"strings.Index":       {total, textIndex(strings.Index)},
	"strings.LastIndex":   {total, textIndex(strings.LastIndex)},
	"strings.IndexAny":    {total, textIndex(strings.IndexAny)},
	"strings.Count":       {total, textIndex(strings.Count)},
	"strings.Compare":     {total, textIndex(strings.Compare)},
	//lint:ignore SA1019 Match callers of strings.Title, including Go's JSON tests.
	"strings.Title":      {partial, textMap(strings.Title)},
	"strings.ToLower":    {partial, textMap(strings.ToLower)},
	"strings.ToUpper":    {partial, textMap(strings.ToUpper)},
	"strings.TrimSpace":  {total, textMap(strings.TrimSpace)},
	"strings.Trim":       {total, textJoin(strings.Trim)},
	"strings.TrimLeft":   {total, textJoin(strings.TrimLeft)},
	"strings.TrimRight":  {total, textJoin(strings.TrimRight)},
	"strings.TrimPrefix": {total, textJoin(strings.TrimPrefix)},
	"strings.TrimSuffix": {total, textJoin(strings.TrimSuffix)},
	"strings.ReplaceAll": {partial, func(v *executor, a words) int64 {
		return replace(v, "strings.ReplaceAll", a, -1)
	}},
	"strings.Replace": {partial, func(v *executor, a words) int64 {
		return replace(v, "strings.Replace", a, int(a[3]))
	}},
	"strings.Repeat": {partial, func(v *executor, a words) int64 {
		if a[1] < 0 {
			panic(libraryPanic("strings: negative Repeat count"))
		}
		if hi, n := bits.Mul(uint(len(v.text[a[0]])), uint(a[1])); hi > 0 || n > math.MaxInt {
			panic(libraryPanic("strings: Repeat output length overflow"))
		} else {
			checkText("strings.Repeat", int64(n))
		}
		return v.str(strings.Repeat(v.text[a[0]], int(a[1])))
	}},
	"strings.IndexByte": {total, func(v *executor, a words) int64 {
		return int64(strings.IndexByte(v.text[a[0]], byte(a[1])))
	}},
	"strings.LastIndexByte": {total, func(v *executor, a words) int64 {
		return int64(strings.LastIndexByte(v.text[a[0]], byte(a[1])))
	}},
	"strings.Cut": {total, func(v *executor, a words) int64 {
		before, after, found := strings.Cut(v.text[a[0]], v.text[a[1]])
		return v.pack(v.str(before), v.str(after), boolWord(found))
	}},
	"strings.CutPrefix": {total, textCut(strings.CutPrefix)},
	"strings.CutSuffix": {total, textCut(strings.CutSuffix)},
	"strings.Join": {partial, func(v *executor, a words) int64 {
		var parts []string
		n := int64(0)
		if a[0] != 0 {
			header := v.values[a[0]]
			parts = make([]string, header[1])
			for i := range parts {
				parts[i] = v.text[v.Load(header[0]+int64(i))]
				n += int64(len(parts[i]) + len(v.text[a[1]]))
			}
		}
		checkText("strings.Join", n-int64(len(v.text[a[1]])))
		return v.str(strings.Join(parts, v.text[a[1]]))
	}},
	"strings.Split": {partial, func(v *executor, a words) int64 {
		return v.splitText(v.text[a[0]], v.text[a[1]], -1)
	}},
	"strings.SplitN": {partial, func(v *executor, a words) int64 {
		n := int(a[2])
		if n == 0 {
			return 0
		}
		return v.splitText(v.text[a[0]], v.text[a[1]], n)
	}},
	"strings.Fields": {partial, func(v *executor, a words) int64 {
		var parts []string
		for part := range strings.FieldsSeq(v.text[a[0]]) {
			if parts = append(parts, part); len(parts) > maxWords {
				break
			}
		}
		return v.texts(parts, len(parts))
	}},
}

// splitText bounds both the result and the slice of string headers that
// SplitN reserves up front. Keep the extra part so texts rejects overflow.
func (v *executor) splitText(s, sep string, n int) int64 {
	// A positive limit reserves spare slots even if the separator is
	// absent. Only the model needs to allocate them.
	capacity := 0
	if n > 0 && sep != "" {
		capacity = min(n, len(s)+1)
	}
	if n < 0 || n > maxWords {
		n = maxWords + 1
	}
	if n > 64 && sep != "" {
		n = min(n, strings.Count(s, sep)+1)
	}
	parts := strings.SplitN(s, sep, n)
	return v.texts(parts, max(len(parts), capacity))
}

// texts stores strings in a new []string. Callers stop after maxWords+1
// parts even if the configured heap could fit more.
func (v *executor) texts(parts []string, capacity int) int64 {
	base := v.allocateSlice(int64(capacity), types.Typ[types.String])
	for i, s := range parts {
		v.Store(base+int64(i), v.str(s))
	}
	return v.pack(base, int64(len(parts)), int64(capacity))
}

func textPredicate(f func(string, string) bool) wordFunc {
	return func(v *executor, a words) int64 { return boolWord(f(v.text[a[0]], v.text[a[1]])) }
}

func textIndex(f func(string, string) int) wordFunc {
	return func(v *executor, a words) int64 { return int64(f(v.text[a[0]], v.text[a[1]])) }
}

func textMap(f func(string) string) wordFunc {
	return func(v *executor, a words) int64 { return v.str(f(v.text[a[0]])) }
}

func textJoin(f func(string, string) string) wordFunc {
	return func(v *executor, a words) int64 { return v.str(f(v.text[a[0]], v.text[a[1]])) }
}

func textCut(f func(string, string) (string, bool)) wordFunc {
	return func(v *executor, a words) int64 {
		rest, found := f(v.text[a[0]], v.text[a[1]])
		return v.pack(v.str(rest), boolWord(found))
	}
}

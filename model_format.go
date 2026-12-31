package schedtest

import (
	"errors"
	"fmt"
	"go/types"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"unicode/utf8"

	"github.com/loov/schedtest/internal/modelruntime"
	"golang.org/x/tools/go/ssa"
)

// formatArgs converts the variadic operands of a fmt call to host values
// that fmt prints the same way: strings, booleans, numbers, nil, errno
// values and the text of modeled errors. Values whose type has methods
// fmt would call, such as String, are model limitations.
func (v *executor) formatArgs(slice ssa.Value, operands []formatOperand) []any {
	base, n, _, _ := v.slice(slice)
	values := make([]any, n)
	var size int64
	for i := range values {
		x := v.Load(base + int64(i))
		switch {
		case x == 0:
		case i < len(operands) && operands[i].field:
			// A star consumes a width or precision. fmt only inspects its
			// integer kind, even when the operand implements error.
			if kindOf(x) == wordBox && hasInfo(v.dynamicType(x), types.IsInteger) {
				values[i] = v.formatArg(v.dynamicType(x), v.values[-stackBase-x][1])
			}
		case v.isErrno(x):
			values[i] = syscall.Errno(v.values[-stackBase-x][1])
		case v.builtinError(x):
			values[i] = errors.New(v.errorText(x))
		case kindOf(x) == wordBox:
			t := v.dynamicType(x)
			b, ok := t.Underlying().(*types.Basic)
			if !ok || b.Info()&(types.IsString|types.IsBoolean|types.IsNumeric) == 0 || types.NewMethodSet(t).Len() > 0 {
				panic(modelruntime.Limitation("unsupported fmt operand of type " + t.String()))
			}
			values[i] = v.formatArg(t, v.values[-stackBase-x][1])
		default:
			panic(modelruntime.Limitation("unsupported fmt operand of type " + v.dynamicType(x).String()))
		}
		size = checkOperand(size, values[i])
	}
	return values
}

// checkOperand limits the total text before formatting another operand,
// which may itself require building a large joined error message.
func checkOperand(size int64, x any) int64 {
	switch x := x.(type) {
	case string:
		size += int64(len(x))
	case error:
		size += int64(len(x.Error()))
	}
	checkText("fmt operand text", size)
	return size
}

// customOperands reports whether a fmt call needs to run Error methods.
// Only the first such operand is stable until the call starts.
func (v *executor) customOperands(slice ssa.Value, operands []formatOperand) bool {
	base, n, _, _ := v.slice(slice)
	for i := range n {
		if i < int64(len(operands)) && operands[i].field {
			continue
		}
		x := v.Load(base + i)
		if v.customJoin(x) {
			return true
		}
		if kindOf(x) != wordBox || !types.Implements(v.dynamicType(x), errorType.Underlying().(*types.Interface)) {
			continue
		}
		verb := byte('v')
		if operands != nil {
			if i >= int64(len(operands)) {
				verb = 0
			} else {
				verb = operands[i].verb
			}
		}
		if !v.hostFormatsError(x, verb) {
			return true
		}
	}
	return false
}

// hostFormatsError checks the same dispatch table as an Error call.
// Numeric verbs still format the underlying Errno regardless of Error.
func (v *executor) hostFormatsError(x int64, verb byte) bool {
	method := errorType.Underlying().(*types.Interface).Method(0)
	return v.builtinErrorMethod(x, method) || v.isErrno(x) && strings.IndexByte("dboOcU*", verb) >= 0
}

// customOperand checks the current operand just before the library copy
// calls Error. Earlier methods can change the variadic slice in place.
func (v *executor) customOperand(x int64, verb byte, sprint bool) bool {
	if v.hostFormatsError(x, verb) {
		return false
	}
	if sprint && !v.isErrno(x) {
		panic(modelruntime.Limitation("unsupported fmt.Sprint operand of type " + v.dynamicType(x).String()))
	}
	t := v.dynamicType(x)
	_, pointer := t.Underlying().(*types.Pointer)
	switch {
	case verb == 0:
		panic(modelruntime.Limitation("fmt operand of type " + t.String() + " without a verb"))
	case !strings.ContainsRune("vsqxXw", rune(verb)):
		panic(modelruntime.Limitation(fmt.Sprintf("unsupported fmt verb %%%c for an error of type %s", verb, t)))
	case types.NewMethodSet(t).Lookup(nil, "Format") != nil:
		panic(modelruntime.Limitation("unsupported fmt operand of type " + t.String() + " with a Format method"))
	case pointer && v.values[-stackBase-x][1] == 0:
		panic(modelruntime.Limitation("unsupported fmt operand, a nil error of type " + t.String()))
	}
	return true
}

// formatPanic explains why a panic in an Error method that a fmt call runs
// ends the path. fmt recovers it and prints it in place of the operand.
const formatPanic = "fmt operand with an Error method that panics"

// formatsErrors reports whether fn calls Error methods on behalf of fmt.
func formatsErrors(fn *ssa.Function) bool {
	return fn.Name() == "errorOperands" && fn.Pkg != nil && fn.Pkg.Pkg.Path() == libModelPath
}

// formatting reports whether the actor runs an Error method for fmt.
func (v *executor) formatting() bool {
	return slices.ContainsFunc(v.t.frames, func(f frame) bool { return formatsErrors(f.fn) })
}

// A formatPlan checks the verbs before dispatching any custom error
// methods. Both the dispatch and the host formatting use this plan.
type formatPlan struct {
	format   string
	operands []formatOperand
	wrap     int // index of the wrapped operand, or -1
	at       int // offset of its w
}

// An asterisk can be a width or precision, or the verb itself after
// another width. Only the latter makes fmt print the operand type.
type formatOperand struct {
	verb  byte
	field bool
	plain bool // no flags, width or precision
}

// verbs passes the byte for each operand to the library copy. Neither
// kind of asterisk calls Error. A zero marks an integer field.
func (p formatPlan) verbs() string {
	verbs := make([]byte, len(p.operands))
	for i, op := range p.operands {
		if op.field {
			verbs[i] = 0
		} else {
			verbs[i] = op.verb
		}
	}
	return string(verbs)
}

func (v *executor) sprintf(plan formatPlan, textArgs, original ssa.Value) string {
	values := v.formatArgs(textArgs, plan.operands)
	// A frozen Error result represents the text, not the dynamic type
	// that fmt prints for extra arguments.
	extra := v.formatNames(textArgs, original, plan.operands, values)
	format := plan.format
	if wrap := plan.wrap; wrap >= 0 && wrap < len(values) {
		format = format[:plan.at] + "v" + format[plan.at+1:]
		if values[wrap] == nil {
			values[wrap] = "%!w(<nil>)"
		} else if _, ok := values[wrap].(error); !ok {
			panic(modelruntime.Limitation(fmt.Sprintf("%%w with an operand of type %T, which is not an error", values[wrap])))
		}
	}
	if extra == "" {
		return checkedSprintf(format, values)
	}
	text := checkedSprintf(format, values[:len(plan.operands)])
	checkText("a string", int64(len(text))+int64(len(extra)))
	return text + extra
}

// A plain mismatched verb prints the type and the default value.
// fmt would otherwise see only the host value's underlying type.
type badFormatVerb struct {
	name  string
	value any
}

func (x badFormatVerb) Format(f fmt.State, verb rune) {
	fmt.Fprintf(f, "%%!%c(%s=%v)", verb, x.name, x.value)
}

// formatNames substitutes only operands whose type is visible in a
// diagnostic. In particular a width must remain an integer. Extra
// arguments bypass fmt.Formatter, so emit their suffix separately.
func (v *executor) formatNames(textArgs, original ssa.Value, operands []formatOperand, values []any) string {
	var extra strings.Builder
	base, n, _, _ := v.slice(textArgs)
	extras, _, _, _ := v.slice(original)
	for i := range n {
		if i >= int64(len(operands)) {
			x := v.Load(extras + i)
			if extra.Len() == 0 {
				extra.WriteString("%!(EXTRA ")
			} else {
				extra.WriteString(", ")
			}
			if x == 0 {
				extra.WriteString("<nil>")
			} else {
				fmt.Fprintf(&extra, "%s=%v", v.dynamicTypeName(x), values[i])
			}
			checkText("a string", int64(extra.Len()))
			continue
		}
		// Match verbs against the frozen operand. An integer with an
		// Error method may now be a string or a wrapped error.
		x := v.Load(base + i)
		if x == 0 || v.isErrno(x) {
			continue
		}
		t := v.dynamicType(x)
		if _, basic := types.Unalias(t).(*types.Basic); basic {
			continue
		}
		fits := "vsxXqw" // an error
		switch {
		case hasInfo(t, types.IsBoolean):
			fits = "vt"
		case floating(t):
			fits = "vbeEfFgGxX"
		case hasInfo(t, types.IsInteger):
			fits = "vdboOxXcqU"
		case hasInfo(t, types.IsString):
			fits = "vsxXq"
		}
		op := operands[i]
		if op.field || strings.IndexByte(fits, op.verb) >= 0 {
			continue
		}
		if !op.plain || op.verb >= 0x80 || !hasInfo(t, types.IsBoolean|types.IsNumeric|types.IsString) {
			panic(modelruntime.Limitation("unsupported fmt diagnostic for an operand of type " + t.String()))
		}
		values[i] = badFormatVerb{v.dynamicTypeName(x), values[i]}
	}
	if extra.Len() > 0 {
		extra.WriteByte(')')
	}
	return extra.String()
}

// errorf models fmt.Errorf with at most one %w. It formats the operands in
// text and wraps the one from operands. A %w without an operand wraps
// nothing.
func (v *executor) errorf(plan formatPlan, text, operands ssa.Value) int64 {
	msg := v.str(v.sprintf(plan, text, operands))
	wrap := plan.wrap
	base, n, _, _ := v.slice(operands)
	if wrap < 0 || int64(wrap) >= n {
		return v.newError(msg, false, nil)
	}
	// fmt takes the wrapped error from the final slot with a comma-ok
	// assertion, even if a later Error method replaced that slot.
	x := v.Load(base + int64(wrap))
	if x != 0 && !types.Implements(v.dynamicType(x), errorType.Underlying().(*types.Interface)) {
		x = 0
	}
	return v.newError(msg, false, []int64{x})
}

// parseFormat rejects verbs whose output the host values would change.
// Only fmt.Errorf accepts a single plain %w.
func parseFormat(format string, errorf bool) formatPlan {
	plan := formatPlan{format: format, operands: []formatOperand{}, wrap: -1}
	for i := 0; i < len(format); i++ {
		if format[i] != '%' {
			continue
		}
		i++
		start := i
		formatFields(format, &i, nil, func(bool) int64 {
			plan.operands = append(plan.operands, formatOperand{verb: '*', field: true})
			return 0
		})
		if i == len(format) {
			break
		}
		flags, verb := format[start:i], format[i]
		switch {
		case verb == '%':
			continue
		case verb == 'T' || verb == 'p' || verb == 'v' && strings.Contains(flags, "#"):
			panic(modelruntime.Limitation(fmt.Sprintf("unsupported fmt verb %%%s%c", flags, verb)))
		case verb == 'w':
			if !errorf {
				panic(modelruntime.Limitation("%w outside fmt.Errorf"))
			}
			if plan.wrap >= 0 || flags != "" {
				panic(modelruntime.Limitation("fmt.Errorf supports a single plain %w"))
			}
			plan.wrap, plan.at = len(plan.operands), i
		}
		plan.operands = append(plan.operands, formatOperand{verb: verb, plain: flags == ""})
	}
	return plan
}

func checkedSprintf(format string, values []any) string {
	checkFormat(format, values)
	s := fmt.Sprintf(format, values...)
	checkText("a string", int64(len(s)))
	return s
}

// checkFormat bounds the cumulative padding before fmt allocates it.
// fmt limits individual fields, but a loop can request many wide fields.
// Assertions also accept indexes, which can reuse the same operand.
func checkFormat(format string, values []any) {
	if !checkPadding(format, values) {
		panic(modelruntime.Limitation("invalid fmt operand index"))
	}
}

// checkPadding returns false when an invalid index makes it impossible
// to associate the remaining fields with their operands.
func checkPadding(format string, values []any) bool {
	valid := true
	arg := 0
	var size int64
	for i := 0; i < len(format); i++ {
		if format[i] != '%' {
			size++
			continue
		}
		i++
		start := i
		width, prec := formatFields(format, &i, func(_ int, n int64) {
			if n < 1 || n > int64(len(values)) {
				valid = false
				return
			}
			arg = int(n) - 1
		}, func(precision bool) int64 {
			if arg < len(values) {
				x := reflect.ValueOf(values[arg])
				arg++
				// fmt treats larger dynamic widths as invalid.
				if x.CanInt() {
					if n := x.Int(); n >= -1e6 && n <= 1e6 && (!precision || n >= 0) {
						return max(n, -n)
					}
				} else if x.CanUint() && x.Uint() <= 1e6 {
					return int64(x.Uint())
				}
			}
			if precision {
				size += int64(len("%!(BADPREC)"))
				return -1
			}
			size += int64(len("%!(BADWIDTH)"))
			return 0
		})
		if !valid {
			return false
		}
		if i == len(format) {
			size += int64(len("%!(NOVERB)"))
			break
		}
		if format[i] == '%' {
			size++
			continue
		}
		if arg >= len(values) {
			verb, n := utf8.DecodeRuneInString(format[i:])
			size += int64(len("%!(MISSING)") + utf8.RuneLen(verb))
			i += n - 1
			continue
		}
		checkText("fmt field width", size+width)
		flags, verb := format[start:i], format[i]
		field := max(width, prec)
		switch x := values[arg].(type) {
		case string:
			field = textFieldSize(x, flags, verb, width, prec)
		case error:
			// A numeric verb can format the underlying Errno.
			if strings.IndexByte("vsqxX", verb) >= 0 {
				field = textFieldSize(x.Error(), flags, verb, width, prec)
			}
		case complex64, complex128:
			// Width and precision apply to both parts of (a+bi).
			field = 2*field + 3
		}
		size += field
		checkText("a string", size)
		arg++
	}
	checkText("a string", size)
	return true
}

// textFieldSize counts the encoded bytes including padding, which fmt
// measures in runes. Count escapes in bounded chunks so preflight never
// builds a second copy of the entire result.
func textFieldSize(text, flags string, verb byte, width, prec int64) int64 {
	text = formatPrefix(text, verb, prec)
	size := int64(len(text))
	sharp := strings.Contains(flags, "#")
	switch {
	case verb == 'x' || verb == 'X':
		size *= 2
		if len(text) > 0 {
			if strings.Contains(flags, " ") {
				if sharp {
					size *= 2
				}
				size += int64(len(text) - 1)
			} else if sharp {
				size += 2
			}
		}
		return max(size, width)
	case verb == 'q' && sharp && strconv.CanBackquote(text):
		size += 2
		width -= 2
	case verb == 'q' || verb == 'v' && sharp:
		quote := strconv.AppendQuote
		if verb == 'q' && strings.Contains(flags, "+") {
			quote = strconv.AppendQuoteToASCII
		}
		size, width = 2, width-2
		const chunk = 64
		var buf [chunk*10 + 2]byte // up to ten bytes per escaped rune
		for len(text) != 0 {
			part := formatPrefix(text, 's', chunk)
			q := quote(buf[:0], part)
			size += int64(len(q) - 2)
			if width > 0 {
				width -= int64(utf8.RuneCount(q) - 2)
			}
			text = text[len(part):]
		}
	}
	if width > 0 {
		width -= int64(utf8.RuneCountInString(text))
	}
	return size + max(0, width)
}

// formatPrefix applies string precision before estimating the output.
// Hex precision counts bytes. Other text verbs count runes, and a
// negative dynamic precision leaves the operand intact.
func formatPrefix(text string, verb byte, prec int64) string {
	if prec < 0 || prec >= int64(len(text)) {
		return text
	}
	if verb == 'x' || verb == 'X' {
		return text[:prec]
	}
	for i := range text {
		if prec == 0 {
			return text[:i]
		}
		prec--
	}
	return text
}

// formatFields leaves i at the verb. Both operand selection and the
// allocation check must consume exactly one width and one optional
// precision. In %**v the second star is the verb and v is plain text.
func formatFields(format string, i *int, index func(int, int64), star func(precision bool) int64) (width, precision int64) {
	take := func(c byte) bool {
		if *i < len(format) && format[*i] == c {
			*i++
			return true
		}
		return false
	}
	for *i < len(format) && strings.IndexByte("+-# 0", format[*i]) >= 0 {
		*i++
	}
	position := func() bool {
		start := *i
		if !take('[') {
			return false
		}
		if index == nil {
			panic(modelruntime.Limitation("explicit fmt operand indexes are unsupported"))
		}
		n := formatNumber(format, i)
		if *i == start+1 || !take(']') {
			// fmt skips a malformed index through its closing bracket,
			// or just the opening bracket if there is no complete index.
			*i = start + 1
			if len(format)-start >= 3 {
				if end := strings.IndexByte(format[*i:], ']'); end >= 0 {
					*i += end + 1
				}
			}
			index(start, 0)
			return false
		}
		index(start, n)
		return true
	}
	indexed := position()
	if take('*') {
		width = star(false)
		indexed = false
	} else {
		// In %[1]2s and %[1].2s fmt prints BADINDEX without taking
		// the operand. Never charge the following width to another slot.
		start := *i
		width = formatNumber(format, i)
		if indexed && *i != start {
			index(*i, 0)
		}
	}
	precision = -1
	if *i+1 < len(format) && take('.') {
		if indexed {
			index(*i, 0)
		}
		indexed = position()
		if take('*') {
			precision = star(true)
			indexed = false
		} else {
			precision = formatNumber(format, i)
		}
	}
	if !indexed {
		position()
	}
	return width, precision
}

// formatNumber reads a decimal field without overflowing on long input.
func formatNumber(format string, i *int) int64 {
	var n int64
	for *i < len(format) && '0' <= format[*i] && format[*i] <= '9' {
		// fmt stops parsing the entire format on numeric overflow.
		if n > 1e6 {
			*i = len(format)
			return 0
		}
		n = n*10 + int64(format[*i]-'0')
		*i++
	}
	return n
}

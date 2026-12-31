package contract

import (
	"go/types"
	"strings"

	"github.com/loov/schedtest/internal/gosource"
)

// library describes the functions of a package that the analysis does not
// see. Its functions never unlock a mutex on their own. A package without
// an entry could do anything with what it gets.
//
// Names are separated by spaces. A method follows its type or a variable
// of its type, as in Buffer.Write.
type library struct {
	// calls names the methods that the package can call on a value passed
	// to it. The package calls a function only if a parameter is one or
	// if runs has it.
	calls string
	// runs lists functions that call an argument passed as an interface.
	runs string
	// fills says that the package can set the fields of a struct.
	fills bool
	// installs lists functions that keep an argument for later calls of
	// other functions, whose operands do not show it.
	installs string
	// reads lists functions that leave all memory behind their arguments
	// unchanged and return no reference to it.
	reads string
	// writes lists functions that change what the first argument or the
	// receiver leads to, and only read the others.
	writes string
	// views lists functions that only read, but return a part or a
	// wrapper of an argument.
	views string
	// results lists functions such as sync.OnceFunc that leave callbacks
	// to their result. The result calls only what its arguments hold.
	results string
}

const (
	streamCalls  = "Read Write Close Seek ReadAt WriteAt ReadFrom WriteTo ReadByte UnreadByte WriteByte ReadRune UnreadRune WriteString"
	formatCalls  = "Error Flag Format GoString Precision Read ReadRune Scan String Token UnreadRune Width Write"
	contextCalls = "AfterFunc Deadline Done Err Error String Value"
	errorCalls   = "As Error Is Unwrap"
	// encoding/json is built on encoding/json/v2, which has methods of its
	// own and formats some errors.
	encodeCalls = errorCalls + " AppendStackPointer AppendText Format GoString IsZero MarshalJSON MarshalJSONTo MarshalText " +
		"Read String UnmarshalJSON UnmarshalJSONFrom UnmarshalText Write"
	// The default loggers of log and log/slog write to each other.
	logCalls   = formatCalls + " " + encodeCalls + " " + contextCalls + " Enabled Handle Level LogValue WithAttrs WithGroup"
	fileCalls  = "Close Info IsDir Lstat ModTime Mode Name Open ReadDir ReadFile ReadLink Size Stat Sys Type"
	orderCalls = "AppendUint16 AppendUint32 AppendUint64 PutUint16 PutUint32 PutUint64 String Uint16 Uint32 Uint64"
)

var libraries = map[string]*library{
	"": {}, // the Error method of the predeclared error
	"bufio": {
		calls:    streamCalls,
		installs: "Reader.Reset Scanner.Split Writer.Reset",
		writes:   "Writer.Write Writer.WriteString",
	},
	"bytes": {
		calls: streamCalls,
		reads: "Clone Compare Contains ContainsAny ContainsFunc ContainsRune Count Equal EqualFold HasPrefix HasSuffix " +
			"Index IndexAny IndexByte IndexFunc IndexRune Join LastIndex LastIndexAny LastIndexByte LastIndexFunc Map NewReader " +
			"Repeat Replace ReplaceAll Runes Title ToLower ToLowerSpecial ToTitle ToTitleSpecial ToUpper ToUpperSpecial ToValidUTF8",
		writes: "Buffer.Write Buffer.WriteString",
		views: "Cut CutPrefix CutSuffix Fields FieldsFunc Split SplitAfter SplitAfterN SplitN " +
			"Trim TrimFunc TrimLeft TrimLeftFunc TrimPrefix TrimRight TrimRightFunc TrimSpace TrimSuffix",
	},
	"cmp":            {},
	"container/heap": {calls: "Len Less Pop Push Swap"},
	"container/list": {},
	"container/ring": {},
	"context": {
		calls:   contextCalls,
		reads:   "Cause WithCancel WithCancelCause WithDeadline WithDeadlineCause WithTimeout WithTimeoutCause WithoutCancel",
		results: "AfterFunc Background TODO WithCancel WithCancelCause WithDeadline WithDeadlineCause WithTimeout WithTimeoutCause",
	},
	"crypto/md5":      {reads: "Sum"},
	"crypto/sha1":     {reads: "Sum"},
	"crypto/sha256":   {reads: "Sum224 Sum256"},
	"crypto/sha512":   {reads: "Sum384 Sum512"},
	"encoding/base64": {calls: streamCalls, reads: "Encoding.EncodeToString"},
	"encoding/binary": {
		calls:  streamCalls + " " + orderCalls,
		fills:  true,
		reads:  "Size Uvarint Varint " + byteOrder("ByteOrder") + byteOrder("BigEndian") + byteOrder("LittleEndian") + byteOrder("NativeEndian"),
		writes: "Write",
	},
	"encoding/hex":  {calls: streamCalls, reads: "EncodeToString"},
	"encoding/json": {calls: encodeCalls, fills: true, reads: "Marshal MarshalIndent Valid", writes: "Encoder.Encode"},
	"errors":        {calls: errorCalls, reads: "Is Join Unwrap"},
	"fmt": {
		calls:  formatCalls,
		reads:  "Errorf Print Printf Println Sprint Sprintf Sprintln",
		writes: "Fprint Fprintf Fprintln",
	},
	"hash":                       {},
	"hash/adler32":               {reads: "Checksum"},
	"hash/crc32":                 {reads: "Checksum ChecksumIEEE Update"},
	"hash/crc64":                 {reads: "Checksum Update"},
	"hash/fnv":                   {},
	"hash/maphash":               {reads: "Bytes Comparable String", writes: "Hash.Write"},
	"io":                         {calls: streamCalls + " Error", writes: "WriteString Writer.Write StringWriter.WriteString"},
	"iter":                       {},
	"log":                        {calls: logCalls, installs: "Logger.SetOutput SetOutput", reads: "Fatal Fatalf Fatalln Output Panic Panicf Panicln Print Printf Println", writes: "Logger.Fatal Logger.Fatalf Logger.Fatalln Logger.Output Logger.Panic Logger.Panicf Logger.Panicln Logger.Print Logger.Printf Logger.Println"},
	"log/slog":                   {calls: logCalls, installs: "SetDefault", reads: "Debug Error Info Log Warn", writes: "Logger.Debug Logger.Error Logger.Info Logger.Log Logger.Warn"},
	"maps":                       {reads: "Equal"},
	"math":                       {},
	"math/bits":                  {},
	"math/rand":                  {calls: "Int63 Seed Uint64"},
	"math/rand/v2":               {calls: "Uint64"},
	"os":                         {calls: streamCalls + " " + fileCalls + " " + errorCalls + " Signal String SyscallConn Timeout", reads: "WriteFile", writes: "File.Write File.WriteAt File.WriteString"},
	"path":                       {reads: "Join"},
	"path/filepath":              {calls: errorCalls + " " + fileCalls, reads: "Join"},
	"regexp":                     {calls: "Error ReadRune", reads: "Match Regexp.FindIndex Regexp.FindSubmatchIndex Regexp.Match"},
	"runtime":                    {reads: "KeepAlive"},
	"slices":                     {reads: "BinarySearch Compare Contains Equal Index IsSorted Max Min"},
	"sort":                       {calls: "Len Less Swap", reads: "Float64sAreSorted IntsAreSorted IsSorted SearchFloat64s SearchInts SearchStrings SliceIsSorted StringsAreSorted", views: "Reverse"},
	"strconv":                    {calls: "Error"},
	"strings":                    {calls: streamCalls, reads: "Join NewReplacer", writes: "Builder.Write", results: "FieldsFuncSeq FieldsSeq Lines SplitAfterSeq SplitSeq"},
	"sync":                       {results: "OnceFunc OnceValue OnceValues"},
	"sync/atomic":                {reads: "LoadInt32 LoadInt64 LoadPointer LoadUint32 LoadUint64 LoadUintptr"},
	"testing":                    {calls: formatCalls + " " + errorCalls, runs: "F.Fuzz", reads: testMethods("T") + testMethods("B") + testMethods("F") + testMethods("TB")},
	"time":                       {calls: "Error"},
	"unicode":                    {},
	"unicode/utf16":              {reads: "Decode"},
	"unicode/utf8":               {reads: "DecodeLastRune DecodeRune FullRune RuneCount Valid"},
	gosource.SchedtestPath:       {calls: formatCalls + " EncodeState Invariant", results: "Product"},
	gosource.SearchPath:          {calls: formatCalls + " EncodeState Invariant"},
	gosource.NativePath:          {calls: formatCalls + " EncodeState Invariant"},
	gosource.MachinePath:         {calls: formatCalls},
	"golang.org/x/sync/errgroup": {calls: contextCalls, reads: "WithContext"},
}

func methods(typ, names string) string {
	var b strings.Builder
	for name := range strings.FieldsSeq(names) {
		b.WriteString(typ + "." + name + " ")
	}
	return b.String()
}

func testMethods(typ string) string {
	return methods(typ, "Error Errorf Fatal Fatalf Helper Log Logf Skip Skipf")
}

func byteOrder(typ string) string { return methods(typ, "Uint16 Uint32 Uint64") }

// libraryOf returns nil for a function that could do anything. The methods
// that a contract calls on lock state never get here.
func libraryOf(pkg *types.Package) *library {
	if pkg == nil {
		return libraries[""]
	}
	return libraries[pkg.Path()]
}

// listed reports whether names, a list of a library, has fn.
func listed(fn *types.Func, names string) bool {
	fn = fn.Origin()
	for name := range strings.FieldsSeq(names) {
		name, method, ok := strings.Cut(name, ".")
		obj := fn.Pkg().Scope().Lookup(name)
		if ok && obj != nil {
			obj, _, _ = types.LookupFieldOrMethod(obj.Type(), true, fn.Pkg(), method)
		}
		if obj == fn {
			return true
		}
	}
	return false
}

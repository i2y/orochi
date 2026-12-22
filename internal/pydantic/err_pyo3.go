// What PyO3 0.30 (the crate's binding to Python) does between Python and Rust:
// the arguments of the module's functions, methods and classes, the conversion
// of objects and the errors of failed conversions, objects and exceptions as
// text. Also the helpers for texts of src/tools.rs, and py_err_string of
// src/errors/mod.rs.

package pydantic

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/i2y/orochi/internal/pyunicode"
	"github.com/i2y/orochi/internal/vm"
)

/* ----- arguments */

// signature describes the parameters of a function: first the positional ones,
// then the keyword-only ones, in the order in which parse returns them.
type signature struct {
	// function is the name in the errors, such as "SchemaValidator.__new__"
	// or "to_json".
	function string
	// positional are the names of the parameters that can be positional. The
	// first positionalOnly of them cannot be keywords, and the first required
	// of them have no default.
	positional     []string
	positionalOnly int
	required       int
	// keywordOnly are the names of the keyword-only parameters, which all have
	// a default, as everywhere in the crate but in the build methods of the
	// URL classes; those name theirs in keywordRequired.
	keywordOnly     []string
	keywordRequired []string
}

// parse puts the arguments of a METH_FASTCALL|METH_KEYWORDS call into out,
// which has one place for each parameter and is NULL in the places of the
// arguments that are not given. It returns false with TypeError set when the
// arguments do not fit.
func (s *signature) parse(ts *TS, args []Value, kwnames *vm.TupleObject, out []Value) bool {
	nargs := len(args)
	if kwnames != nil {
		nargs -= len(kwnames.ObItem)
	}
	if !s.takePositional(ts, args[:nargs], out) {
		return false
	}
	if kwnames != nil {
		var asKeyword []string
		next := 0
		for i, name := range kwnames.ObItem {
			if !s.takeKeyword(ts, name, args[nargs+i], out, &asKeyword, &next) {
				return false
			}
		}
		if len(asKeyword) != 0 {
			return s.positionalAsKeyword(ts, asKeyword)
		}
	}
	return s.checkRequired(ts, nargs, out)
}

// parseTuple is parse for the arguments of a tp_new.
func (s *signature) parseTuple(ts *TS, args *vm.TupleObject, kwds *vm.DictObject, out []Value) bool {
	if !s.takePositional(ts, args.ObItem, out) {
		return false
	}
	if kwds != nil {
		var asKeyword []string
		var name, value Value
		next := 0
		for pos := 0; vm.PyDict_Next(vm.ValueOf(kwds), &pos, &name, &value); {
			if !s.takeKeyword(ts, name, value, out, &asKeyword, &next) {
				return false
			}
		}
		if len(asKeyword) != 0 {
			return s.positionalAsKeyword(ts, asKeyword)
		}
	}
	return s.checkRequired(ts, len(args.ObItem), out)
}

func (s *signature) takePositional(ts *TS, args, out []Value) bool {
	if len(args) > len(s.positional) {
		takes := fmt.Sprint(len(s.positional))
		if s.required != len(s.positional) {
			takes = fmt.Sprintf("from %d to %d", s.required, len(s.positional))
		}
		was := "were"
		if len(args) == 1 {
			was = "was"
		}
		return s.fail(ts, fmt.Sprintf("takes %s positional arguments but %d %s given", takes, len(args), was))
	}
	copy(out, args)
	return true
}

// takeKeyword puts the argument of the name key into its place. *next is the
// index in keywordOnly after that of the last one: calls with many keywords
// mostly have them in the order of the signature.
func (s *signature) takeKeyword(ts *TS, key, value Value, out []Value, asKeyword *[]string, next *int) bool {
	name, ok := vm.PyUnicode_AsGoString(key)
	if ok {
		i := *next
		for range s.keywordOnly {
			if i >= len(s.keywordOnly) {
				i = 0
			}
			if s.keywordOnly[i] == name {
				*next = i + 1
				return s.set(ts, name, value, &out[len(s.positional)+i])
			}
			i++
		}
		for i, p := range s.positional {
			if p == name {
				if i < s.positionalOnly {
					*asKeyword = append(*asKeyword, name)
					return true
				}
				return s.set(ts, name, value, &out[i])
			}
		}
	}
	return s.fail(ts, fmt.Sprintf("got an unexpected keyword argument '%s'", name))
}

func (s *signature) set(ts *TS, name string, value Value, place *Value) bool {
	if !place.IsNULL() {
		return s.fail(ts, fmt.Sprintf("got multiple values for argument '%s'", name))
	}
	*place = value
	return true
}

func (s *signature) checkRequired(ts *TS, nargs int, out []Value) bool {
	if nargs < s.required {
		var missing []string
		for i := nargs; i < s.required; i++ {
			if out[i].IsNULL() {
				missing = append(missing, s.positional[i])
			}
		}
		if len(missing) != 0 {
			return s.missing(ts, "positional", missing)
		}
	}
	if len(s.keywordRequired) != 0 {
		var missing []string
		for _, name := range s.keywordRequired {
			for i, p := range s.keywordOnly {
				if p == name && out[len(s.positional)+i].IsNULL() {
					missing = append(missing, name)
				}
			}
		}
		if len(missing) != 0 {
			return s.missing(ts, "keyword", missing)
		}
	}
	return true
}

func (s *signature) missing(ts *TS, kind string, names []string) bool {
	arguments := "arguments"
	if len(names) == 1 {
		arguments = "argument"
	}
	return s.fail(ts, fmt.Sprintf("missing %d required %s %s: %s", len(names), kind, arguments, parameterList(names)))
}

func (s *signature) positionalAsKeyword(ts *TS, names []string) bool {
	return s.fail(ts, "got some positional-only arguments passed as keyword arguments: "+parameterList(names))
}

func (s *signature) fail(ts *TS, message string) bool {
	vm.PyErr_SetString(ts, vm.PyExc_TypeError, s.function+"() "+message)
	return false
}

// parameterList writes names as 'a', 'b', and 'c'.
func parameterList(names []string) string {
	var b strings.Builder
	for i, name := range names {
		if i != 0 {
			if len(names) > 2 {
				b.WriteByte(',')
			}
			if i == len(names)-1 {
				b.WriteString(" and ")
			} else {
				b.WriteByte(' ')
			}
		}
		b.WriteString("'" + name + "'")
	}
	return b.String()
}

var strAddNote = newInterned("add_note")

// argumentError adds to the exception that is set which argument it is about,
// as PyO3 does when an argument does not convert. It returns false.
func argumentError(ts *TS, name string) bool {
	exc := vm.PyErr_GetRaisedException(ts)
	if exc.IsNULL() {
		return false
	}
	note := vm.PyUnicode_FromString("while processing '" + name + "'")
	if vm.PyObject_CallMethodOneArg(ts, exc, strAddNote.value(ts), note).IsNULL() {
		vm.X_PyErr_Clear(ts)
	}
	vm.PyErr_SetRaisedException(ts, exc)
	return false
}

// The functions below convert an argument that parse returned; name is the
// parameter's. An argument that is not given, or is None where the parameter
// is an Option, gives the zero value. They return false with an exception set.

// argOptBool converts an Option<bool>.
func argOptBool(ts *TS, v Value, name string) (optBool, bool) {
	if v.IsNULL() || vm.Is(v, vm.Py_None) {
		return unset, true
	}
	b, ok := extractBool(ts, v)
	if !ok {
		return unset, argumentError(ts, name)
	}
	return someBool(b), true
}

// argBool converts a bool whose default is def.
func argBool(ts *TS, v Value, name string, def bool) (bool, bool) {
	if v.IsNULL() {
		return def, true
	}
	b, ok := extractBool(ts, v)
	if !ok {
		return false, argumentError(ts, name)
	}
	return b, true
}

// argOpt gives NULL for None, as an Option of an object has it.
func argOpt(v Value) Value {
	if vm.Is(v, vm.Py_None) {
		return vm.NULL
	}
	return v
}

// argOptStr converts an Option of a str: NULL when there is none.
func argOptStr(ts *TS, v Value, name string) (Value, bool) {
	if v = argOpt(v); v.IsNULL() || vm.PyUnicode_Check(v) {
		return v, true
	}
	notInstance(ts, v, "str")
	return vm.NULL, argumentError(ts, name)
}

// argOptDict converts an Option of a dict: NULL when there is none.
func argOptDict(ts *TS, v Value, name string) (Value, bool) {
	if v = argOpt(v); v.IsNULL() || vm.PyDict_Check(v) {
		return v, true
	}
	notInstance(ts, v, "dict")
	return vm.NULL, argumentError(ts, name)
}

// argStr converts a &str that must be there.
func argStr(ts *TS, v Value, name string) (string, bool) {
	s, ok := extractStr(ts, v)
	if !ok {
		return "", argumentError(ts, name)
	}
	return s, true
}

// argOptUsize converts an Option<usize>: -1 when there is none.
func argOptUsize(ts *TS, v Value, name string) (int, bool) {
	if v = argOpt(v); v.IsNULL() {
		return -1, true
	}
	n, ok := extractUsize(ts, v)
	if !ok {
		return -1, argumentError(ts, name)
	}
	return n, true
}

/* ----- conversions */

// notInstance raises the TypeError of a failed cast to the class name.
func notInstance(ts *TS, v Value, name string) {
	setError(ts, vm.PyExc_TypeError, castErrorText(ts, v, name))
}

// castErrorText is the text of the CastError of a cast of v to the class name.
func castErrorText(ts *TS, v Value, name string) string {
	if vm.Is(v, vm.Py_None) {
		return "'None' is not an instance of '" + name + "'"
	}
	return "'" + typeName(ts, v) + "' object is not an instance of '" + name + "'"
}

// typeName returns the __qualname__ of v's class.
func typeName(ts *TS, v Value) string {
	name := vm.PyType_GetQualName(ts, vm.Py_TYPE(v))
	if name.IsNULL() {
		vm.X_PyErr_Clear(ts)
		return "object"
	}
	return toStringLossy(name)
}

// extractBool is extract::<bool>: a bool, or NumPy's.
func extractBool(ts *TS, v Value) (bool, bool) {
	if vm.PyBool_Check(v) {
		return vm.Is(v, vm.Py_True), true
	}
	if isNumPyBool(ts, vm.Py_TYPE(v)) {
		if vm.Py_TYPE(v).NbBool == nil {
			setError(ts, vm.PyExc_TypeError, "object of type '"+displayObject(ts, vm.TypeValue(vm.Py_TYPE(v)))+"' does not define a '__bool__' conversion")
			return false, false
		}
		r := vm.PyObject_IsTrue(ts, v)
		return r > 0, r >= 0
	}
	notInstance(ts, v, "bool")
	return false, false
}

// isNumPyBool says whether t is NumPy's bool, by its names.
func isNumPyBool(ts *TS, t *vm.TypeObject) bool {
	is := func(name Value, texts ...string) bool {
		if name.IsNULL() {
			vm.X_PyErr_Clear(ts)
			return false
		}
		return vm.PyUnicode_Check(name) && slices.Contains(texts, toStringLossy(name))
	}
	return is(vm.PyType_GetModuleName(ts, t), "numpy") && is(vm.PyType_GetName(ts, t), "bool_", "bool")
}

// extractStr is extract::<&str>: the text of a str, or false with TypeError or
// UnicodeEncodeError set.
func extractStr(ts *TS, v Value) (string, bool) {
	if !vm.PyUnicode_Check(v) {
		notInstance(ts, v, "str")
		return "", false
	}
	return strUTF8(ts, v)
}

// extractUsize is extract::<usize>.
//
// orochi: usize goes up to 2**64-1, int only to 2**63-1. No length can reach
// either, so a larger number becomes the largest int.
func extractUsize(ts *TS, v Value) (int, bool) {
	n, ok := extractU64(ts, v)
	return int(min(n, math.MaxInt)), ok
}

// setError raises an exception of the class exc with the text msg.
func setError(ts *TS, exc *vm.TypeObject, msg string) {
	vm.PyErr_SetObject(ts, exc, vm.PyUnicode_FromString(msg))
}

// strUTF8 is to_str: the UTF-8 of the str v, or false with the
// UnicodeEncodeError of a lone surrogate set.
func strUTF8(ts *TS, v Value) (string, bool) {
	return vm.PyUnicode_AsUTF8AndCheck(ts, vm.ObjectOf[vm.StrObject](v))
}

// toStringLossy is to_string_lossy of the str v: each byte of the UTF-8 of a
// lone surrogate becomes U+FFFD.
func toStringLossy(v Value) string {
	s := vm.PyUnicode_AsUTF8(vm.ObjectOf[vm.StrObject](v))
	if utf8.ValidString(s) {
		return s
	}
	var b strings.Builder
	b.Grow(len(s) * 2)
	for _, r := range s {
		b.WriteRune(r)
	}
	return b.String()
}

// extractI64 is extract::<i64>: an int, or an object with __index__.
func extractI64(ts *TS, v Value) (int64, bool) {
	if !vm.PyLong_Check(v) {
		if v = vm.PyNumber_Index(ts, v); v.IsNULL() {
			return 0, false
		}
	}
	n, overflow := vm.PyLong_AsLongAndOverflow(v)
	if overflow != 0 {
		vm.PyErr_SetString(ts, vm.PyExc_OverflowError, "Python int too large to convert to C long")
		return 0, false
	}
	return n, true
}

// extractU64 is extract::<u64>.
func extractU64(ts *TS, v Value) (uint64, bool) {
	if !vm.PyLong_Check(v) {
		if v = vm.PyNumber_Index(ts, v); v.IsNULL() {
			return 0, false
		}
	}
	n := vm.PyLong_AsUnsignedLongLong(ts, v)
	if n == ^uint64(0) && vm.PyErr_Occurred(ts) != nil {
		return 0, false
	}
	return n, true
}

// makeUsize returns the int n.
func makeUsize(n uint64) Value { return vm.PyLong_FromUnsignedLongLong(n) }

// tryI64 is extractI64 without the exception.
func tryI64(ts *TS, v Value) (int64, bool) {
	if vm.PyLong_Check(v) {
		n, overflow := vm.PyLong_AsLongAndOverflow(v)
		return n, overflow == 0
	}
	if vm.Py_TYPE(v).NbIndex == nil {
		return 0, false
	}
	n, ok := extractI64(ts, v)
	if !ok {
		vm.X_PyErr_Clear(ts)
	}
	return n, ok
}

/* ----- objects and exceptions as text */

// displayObject is v.to_string(): str(v). An exception in it is written with
// sys.unraisablehook.
func displayObject(ts *TS, v Value) string { return pythonFormat(ts, v, vm.PyObject_Str(ts, v)) }

func pythonFormat(ts *TS, v, text Value) string {
	if !text.IsNULL() {
		return toStringLossy(text)
	}
	vm.PyErr_WriteUnraisable(ts, v)
	name := vm.PyType_GetName(ts, vm.Py_TYPE(v))
	if name.IsNULL() {
		vm.X_PyErr_Clear(ts)
		return "<unprintable object>"
	}
	return "<unprintable " + toStringLossy(name) + " object>"
}

// takeErrorText takes the exception that is set and returns its text, as
// pyo3 formats a PyErr: "ValueError: text".
func takeErrorText(ts *TS) string {
	exc := vm.PyErr_GetRaisedException(ts)
	if exc.IsNULL() {
		return ""
	}
	vm.X_PyErr_Dropped(ts, exc)
	name := typeName(ts, exc)
	s := vm.PyObject_Str(ts, exc)
	if s.IsNULL() {
		vm.X_PyErr_Clear(ts)
		return name + ": <exception str() failed>"
	}
	return name + ": " + toStringLossy(s)
}

// pyErrString is py_err_string: it takes the exception that is set and returns
// its text, without a colon when str() of the exception is empty.
func pyErrString(ts *TS) string {
	s := takeErrorText(ts)
	if name, empty := strings.CutSuffix(s, ": "); empty && !strings.Contains(name, ": ") {
		return name
	}
	return s
}

// rustDebugString is Rust's format!("{s:?}") of a string.
//
// orochi: Rust and Python agree on which characters are printable, up to the
// version of Unicode that they follow.
func rustDebugString(s string) string {
	var b strings.Builder
	b.Grow(len(s) + 2)
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case 0:
			b.WriteString(`\0`)
		case '\t':
			b.WriteString(`\t`)
		case '\r':
			b.WriteString(`\r`)
		case '\n':
			b.WriteString(`\n`)
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		default:
			if r >= 0x7f && (!pyunicode.IsPrintable(r) || isGraphemeExtend(r)) || r < ' ' {
				b.WriteString(`\u{`)
				const hex = "0123456789abcdef"
				started := false
				for shift := 20; shift >= 0; shift -= 4 {
					d := r >> shift & 15
					if d != 0 || started || shift == 0 {
						started = true
						b.WriteByte(hex[d])
					}
				}
				b.WriteByte('}')
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}

// isGraphemeExtend reports the property Grapheme_Extend.
func isGraphemeExtend(r rune) bool {
	return unicode.In(r, unicode.Me, unicode.Mn, unicode.Other_Grapheme_Extend)
}

// functionName is function_name: the __name__ of f, or its repr.
func functionName(ts *TS, f Value) (string, bool) {
	name := vm.PyObject_GetAttr(ts, f, strDunderName.value(ts))
	if name.IsNULL() {
		vm.X_PyErr_Clear(ts)
		if name = vm.PyObject_Repr(ts, f); name.IsNULL() {
			return "", false
		}
	}
	return extractStr(ts, name)
}

// safeRepr is safe_repr: repr(v), or a text that says that v has none.
func safeRepr(ts *TS, v Value) string {
	r := vm.PyObject_Repr(ts, v)
	if r.IsNULL() {
		// orochi: an exception that ends the program or the run (a cancel, a
		// limit) is not kept: the vm raises it again at its next check.
		vm.X_PyErr_Clear(ts)
		return "<unprintable " + typeName(ts, v) + " object>"
	}
	return toStringLossy(r)
}

// truncateSafeRepr is truncate_safe_repr; a maxLen of 0 is None (50 bytes).
func truncateSafeRepr(ts *TS, v Value, maxLen int) string {
	if maxLen == 0 {
		maxLen = 50
	}
	return truncateText(safeRepr(ts, v), maxLen)
}

// truncateText is write_truncated_to_limited_bytes: s, or its two ends with
// "..." between them when it has more than maxLen bytes.
func truncateText(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	mid := (maxLen + 1) / 2
	return s[:floorCharBoundary(s, mid)] + "..." + s[ceilCharBoundary(s, len(s)-(mid-1)):]
}

// floorCharBoundary is floor_char_boundary: the last start of a character of s
// that is not after index.
func floorCharBoundary(s string, index int) int {
	if index >= len(s) {
		return len(s)
	}
	for index > 0 && !utf8.RuneStart(s[index]) {
		index--
	}
	return index
}

// ceilCharBoundary is ceil_char_boundary: the first start of a character of s
// that is not before index.
func ceilCharBoundary(s string, index int) int {
	for index < len(s) && !utf8.RuneStart(s[index]) {
		index++
	}
	return index
}

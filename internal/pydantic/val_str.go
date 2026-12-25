// Translates src/validators/string.rs.

package pydantic

import (
	"container/list"
	"errors"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/i2y/orochi/internal/pydantic/jiter"
	"github.com/i2y/orochi/internal/pydantic/rustregex"
	"github.com/i2y/orochi/internal/pyunicode"
	"github.com/i2y/orochi/internal/vm"
)

func init() {
	registerValidator("str", func(ts *TS, schema, config Value, _ *definitionsBuilder) (validator, bool) {
		v := &strConstrainedValidator{}
		if !v.fill(ts, schema, config) {
			return nil, false
		}
		if v.hasConstraints() {
			return v, true
		}
		return &strValidator{v.strict, v.coerceNumbersToStr}, true
	})
}

type strValidator struct {
	strict             bool
	coerceNumbersToStr bool
}

func (v *strValidator) validate(ts *TS, in input, st *validationState) (Value, *valError) {
	if in.js != nil && in.js.Kind() == jiter.Str {
		// What follows gives the same with more steps.
		st.floorExactness(exactnessStrict)
		return newOrError(jsonStr(ts, in.js, st.extra.cacheStr))
	}
	s, e, err := in.validateStr(ts, st.strictOr(v.strict), v.coerceNumbersToStr)
	if err != nil {
		return vm.NULL, err
	}
	st.floorExactness(e)
	return newOrError(s.object(ts, st.extra.cacheStr))
}

// newOrError returns v, or errInternal when it is NULL with an exception set.
func newOrError(v Value) (Value, *valError) {
	if v.IsNULL() {
		return v, errInternal
	}
	return v, nil
}

func (*strValidator) getName() string { return "str" }
func (v *strValidator) debugNode() any {
	return debugVariant("Str", "StrValidator",
		debugField{"strict", v.strict}, debugField{"coerce_numbers_to_str", v.coerceNumbersToStr})
}

/* ----- StrConstrainedValidator */

type strConstrainedValidator struct {
	strict               bool
	pattern              *strPatternEngine
	maxLength, minLength int // -1 is None
	stripWhitespace      bool
	toLower, toUpper     bool
	coerceNumbersToStr   bool
	asciiOnly            bool
}

func (v *strConstrainedValidator) fill(ts *TS, schema, config Value) bool {
	pattern, ok := schemaGet(ts, schema, strPattern)
	if !ok {
		return false
	}
	if !pattern.IsNULL() {
		engine := "rust-regex"
		e, ok := schemaOrConfig(ts, schema, config, strRegexEngine, strRegexEngine)
		if !ok {
			return false
		}
		if !e.IsNULL() {
			if engine, ok = extractStr(ts, e); !ok {
				return false
			}
		}
		if v.pattern = compilePattern(ts, pattern, engine); v.pattern == nil {
			return false
		}
	}
	if v.minLength, ok = schemaOrConfigUsize(ts, schema, config, strMinLength, strStrMinLength); !ok {
		return false
	}
	if v.maxLength, ok = schemaOrConfigUsize(ts, schema, config, strMaxLength, strStrMaxLength); !ok {
		return false
	}
	for _, option := range [...]struct {
		schemaKey, configKey internedString
		place                *bool
	}{
		{strStripWhitespace, strStrStripWhitespace, &v.stripWhitespace},
		{strToLower, strStrToLower, &v.toLower},
		{strToUpper, strStrToUpper, &v.toUpper},
		{strCoerceNumbersToStr, strCoerceNumbersToStr, &v.coerceNumbersToStr},
		{strAsciiOnly, strAsciiOnly, &v.asciiOnly},
		{strStrict, strStrict, &v.strict},
	} {
		b, ok := schemaOrConfigBool(ts, schema, config, option.schemaKey, option.configKey)
		if !ok {
			return false
		}
		*option.place = b.or(false)
	}
	return true
}

// hasConstraints is has_constraints_set: whether something is set that
// strValidator does not know.
func (v *strConstrainedValidator) hasConstraints() bool {
	return v.pattern != nil || v.maxLength >= 0 || v.minLength >= 0 ||
		v.stripWhitespace || v.toLower || v.toUpper || v.asciiOnly
}

func (v *strConstrainedValidator) validate(ts *TS, in input, st *validationState) (Value, *valError) {
	either, e, err := in.validateStr(ts, st.strictOr(v.strict), v.coerceNumbersToStr)
	if err != nil {
		return vm.NULL, err
	}
	st.floorExactness(e)
	s, err := either.text(ts)
	if err != nil {
		return vm.NULL, err
	}
	if v.stripWhitespace {
		// Both strings.TrimSpace and str::trim go by the property
		// White_Space of Unicode.
		if t := strings.TrimSpace(s); len(t) != len(s) {
			s = t
			either = eitherStr{s: s}
		}
	}
	if v.asciiOnly && !isASCII(s) {
		return vm.NULL, newValError(errStringNotAscii(), in)
	}
	if v.minLength >= 0 || v.maxLength >= 0 {
		n := utf8.RuneCountInString(s)
		if n < v.minLength {
			return vm.NULL, newValError(errStringTooShort(v.minLength), in)
		}
		if v.maxLength >= 0 && n > v.maxLength {
			return vm.NULL, newValError(errStringTooLong(v.maxLength), in)
		}
	}
	if v.pattern != nil {
		match, ok := v.pattern.isMatch(ts, s, either)
		if !ok {
			return vm.NULL, errInternal
		}
		if !match {
			return vm.NULL, newValError(errStringPatternMismatch(v.pattern.pattern), in)
		}
	}
	switch {
	case v.toLower:
		s = rustLowercase(s)
	case v.toUpper:
		s = rustUppercase(s)
	case !v.stripWhitespace:
		// The text is not changed, so the result can be the str of the input.
		return newOrError(either.object(ts, st.extra.cacheStr))
	}
	return newOrError(newPyString(ts, s, false, st.extra.cacheStr))
}

func (*strConstrainedValidator) getName() string { return "constrained-str" }
func (v *strConstrainedValidator) debugNode() any {
	var pattern any = debugNone
	if v.pattern != nil {
		pattern = debugSome{v.pattern}
	}
	return debugVariant("StrConstrained", "StrConstrainedValidator",
		debugField{"strict", v.strict}, debugField{"pattern", pattern},
		debugField{"max_length", debugOptionalUsize(v.maxLength)},
		debugField{"min_length", debugOptionalUsize(v.minLength)},
		debugField{"strip_whitespace", v.stripWhitespace},
		debugField{"to_lower", v.toLower}, debugField{"to_upper", v.toUpper},
		debugField{"coerce_numbers_to_str", v.coerceNumbersToStr}, debugField{"ascii_only", v.asciiOnly})
}

func isASCII(s string) bool {
	for i := range len(s) {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

/* ----- the case of a text */

// rustLowercase is str::to_lowercase, with the full mappings of Unicode, which
// strings.ToLower does not have.
func rustLowercase(s string) string {
	if isASCII(s) {
		return strings.ToLower(s)
	}
	var b strings.Builder
	b.Grow(len(s))
	var full [3]rune
	for i, r := range s {
		if r == 'Σ' {
			// It has another form at the end of a word.
			if casedBefore(s[:i]) && !casedAfter(s[i+len("Σ"):]) {
				b.WriteRune('ς')
			} else {
				b.WriteRune('σ')
			}
			continue
		}
		for _, c := range full[:pyunicode.ToLowerFull(r, full[:])] {
			b.WriteRune(c)
		}
	}
	return b.String()
}

// casedAfter is case_ignorable_then_cased from the start of s: whether the
// first character that counts is cased. casedBefore goes from the end.
func casedAfter(s string) bool {
	for _, r := range s {
		if !pyunicode.IsCaseIgnorable(r) {
			return pyunicode.IsCased(r)
		}
	}
	return false
}

func casedBefore(s string) bool {
	for len(s) > 0 {
		r, n := utf8.DecodeLastRuneInString(s)
		if !pyunicode.IsCaseIgnorable(r) {
			return pyunicode.IsCased(r)
		}
		s = s[:len(s)-n]
	}
	return false
}

// rustUppercase is str::to_uppercase.
func rustUppercase(s string) string {
	if isASCII(s) {
		return strings.ToUpper(s)
	}
	var b strings.Builder
	b.Grow(len(s))
	var full [3]rune
	for _, r := range s {
		for _, c := range full[:pyunicode.ToUpperFull(r, full[:])] {
			b.WriteRune(c)
		}
	}
	return b.String()
}

/* ----- Pattern */

// strPatternEngine is Pattern with its RegexEngine: regex, or python, a pattern
// of the module re, when that is nil.
type strPatternEngine struct {
	pattern string
	regex   *rustregex.Regexp
	python  Value
}

// compilePattern is Pattern::compile; nil with an exception set on failure.
func compilePattern(ts *TS, pattern Value, engine string) *strPatternEngine {
	text, ok := patternText(ts, pattern)
	if !ok {
		return nil
	}
	compile := vm.PyImport_ImportModuleAttrString(ts, "re", "compile")
	if compile.IsNULL() {
		return nil
	}
	class := vm.PyImport_ImportModuleAttrString(ts, "re", "Pattern")
	if class.IsNULL() {
		return nil
	}
	switch r := vm.PyObject_IsInstance(ts, pattern, class); {
	case r < 0:
		return nil
	case r > 0:
		// A compiled pattern stays with the module re, so that its flags
		// count.
		return &strPatternEngine{pattern: text, python: pattern}
	}
	switch engine {
	case "rust-regex":
		regex, err := regexCache.get(text)
		if err != nil {
			raiseSchemaError(ts, "%s", err.Error())
			return nil
		}
		return &strPatternEngine{pattern: text, regex: regex}
	case "python-re":
		compiled := vm.PyObject_CallOneArg(ts, compile, pattern)
		if compiled.IsNULL() {
			return nil
		}
		return &strPatternEngine{pattern: text, python: compiled}
	}
	raiseSchemaError(ts, "Invalid regex engine: %s", engine)
	return nil
}

// patternText is extract_pattern_str.
func patternText(ts *TS, pattern Value) (string, bool) {
	if vm.PyUnicode_Check(pattern) {
		return displayObject(ts, pattern), true
	}
	if attribute := vm.PyObject_GetAttr(ts, pattern, strPattern.value(ts)); !attribute.IsNULL() {
		if s, ok := extractStr(ts, attribute); ok {
			return s, true
		}
	}
	vm.X_PyErr_Clear(ts)
	return "", raiseSchemaError(ts, "Invalid pattern, must be str or re.Pattern: %s", displayObject(ts, pattern))
}

var errInterrupted = errors.New("an exception is set")

// longText is the length from which on a search looks now and then whether the
// run is to end.
const longText = 1 << 14

// isMatch is is_match for the text s, which is that of str. ok is false with
// an exception set.
func (p *strPatternEngine) isMatch(ts *TS, s string, str eitherStr) (match, ok bool) {
	if p.regex != nil {
		if len(s) < longText {
			return p.regex.MatchString(s), true
		}
		match, err := p.regex.Match(s, func() error {
			if vm.X_Py_CheckVisit(ts) {
				return errInterrupted
			}
			return nil
		})
		return match, err == nil
	}
	target := str.object(ts, cacheStringsNone)
	if target.IsNULL() {
		return false, false
	}
	r := vm.PyObject_CallMethodOneArg(ts, p.python, strSearch.value(ts), target)
	return !r.IsNULL() && !vm.Is(r, vm.Py_None), !r.IsNULL()
}

func (p *strPatternEngine) debugNode() any {
	engine := debugTuple{"PythonRe", []any{p.python}}
	if p.regex != nil {
		engine = debugTuple{"RustRegex", []any{debugTuple{"Regex", []any{p.pattern}}}}
	}
	return debugStruct{"Pattern", []debugField{{"pattern", p.pattern}, {"engine", engine}}}
}

// regexCache is REGEX_CACHE, the patterns that were compiled last. They hold no
// Python object, so all interpreters share it.
var regexCache = regexLRU{index: map[string]*list.Element{}}

const regexCacheSize = 50

type regexLRU struct {
	mu    sync.Mutex
	order list.List // of *rustregex.Regexp, the last used first
	index map[string]*list.Element
}

// find returns the pattern if it is there. The caller holds the lock.
func (c *regexLRU) find(pattern string) *rustregex.Regexp {
	e := c.index[pattern]
	if e == nil {
		return nil
	}
	c.order.MoveToFront(e)
	return e.Value.(*rustregex.Regexp)
}

func (c *regexLRU) lookup(pattern string) *rustregex.Regexp {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.find(pattern)
}

func (c *regexLRU) get(pattern string) (*rustregex.Regexp, error) {
	if regex := c.lookup(pattern); regex != nil {
		return regex, nil
	}
	// Without the lock, so that other goroutines can use the cache meanwhile.
	regex, err := rustregex.Compile(pattern)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if other := c.find(pattern); other != nil {
		return other, nil
	}
	c.index[pattern] = c.order.PushFront(regex)
	if c.order.Len() > regexCacheSize {
		last := c.order.Remove(c.order.Back()).(*rustregex.Regexp)
		delete(c.index, last.String())
	}
	return regex, nil
}

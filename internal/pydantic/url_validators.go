// Translates src/validators/url.rs: the validators url and multi-host-url. Of
// src/validators/literal.rs it has expected_repr and expected_name.

package pydantic

import (
	"strings"

	"github.com/i2y/orochi/internal/pydantic/weburl"
	"github.com/i2y/orochi/internal/vm"
)

func init() {
	registerValidator("url", func(ts *TS, schema, config Value, _ *definitionsBuilder) (validator, bool) {
		v := &urlValidator{}
		return v, v.build(ts, schema, config, "url")
	})
	registerValidator("multi-host-url", func(ts *TS, schema, config Value, _ *definitionsBuilder) (validator, bool) {
		v := &multiHostURLValidator{}
		return v, v.build(ts, schema, config, "multi-host-url")
	})
}

// urlValidator is UrlValidator.
//
// orochi: the crate shares a validator without settings between schemas. Here
// each schema has its own.
type urlValidator struct {
	strict    bool
	maxLength int // -1 is None
	// allowedSchemes is nil for None; expectedSchemes is their text in errors.
	allowedSchemes    map[string]struct{}
	expectedSchemes   string
	hostRequired      bool
	defaultHost       optText
	defaultPort       optPort
	defaultPath       optText
	name              string
	preserveEmptyPath bool
}

// multiHostURLValidator is MultiHostUrlValidator, which has the same settings.
type multiHostURLValidator struct{ urlValidator }

func (v *urlValidator) debugNode() any { return v.debugVariant("Url", "UrlValidator") }

func (v *multiHostURLValidator) debugNode() any {
	return v.debugVariant("MultiHostUrl", "MultiHostUrlValidator")
}

func (v *urlValidator) debugVariant(variant, name string) any {
	var schemes, host, port, path any = debugNone, debugNone, debugNone, debugNone
	if v.allowedSchemes != nil {
		schemes = debugSome{debugTuple{"", []any{sortedSet(v.allowedSchemes), v.expectedSchemes}}}
	}
	if v.defaultHost.set {
		host = debugSome{v.defaultHost.s}
	}
	if v.defaultPort.set {
		port = debugSome{v.defaultPort.n}
	}
	if v.defaultPath.set {
		path = debugSome{v.defaultPath.s}
	}
	return debugVariant(variant, name, debugField{"strict", v.strict}, debugField{"max_length", debugOptionalUsize(v.maxLength)},
		debugField{"allowed_schemes", schemes}, debugField{"host_required", v.hostRequired}, debugField{"default_host", host},
		debugField{"default_port", port}, debugField{"default_path", path}, debugField{"name", v.name},
		debugField{"preserve_empty_path", v.preserveEmptyPath})
}

// simpleURLValidator is get_simple(false, preserveEmptyPath) of both.
func simpleURLValidator(name string, preserveEmptyPath bool) urlValidator {
	return urlValidator{maxLength: -1, name: name, preserveEmptyPath: preserveEmptyPath}
}

func (v *urlValidator) build(ts *TS, schema, config Value, typ string) bool {
	if !v.buildAllowedSchemes(ts, schema, typ) {
		return false
	}
	// The crate converts the default host earlier for this type. That shows in
	// which error comes when several settings are wrong.
	multi := typ == "multi-host-url"
	if multi {
		if !schemaOptText(ts, schema, strDefaultHost, &v.defaultHost) {
			return false
		}
		if strings.Contains(v.defaultHost.s, ",") {
			return raiseSchemaError(ts, "default_host cannot contain a comma, see pydantic-core#326")
		}
	}
	var ok bool
	if v.strict, ok = isStrict(ts, schema, config); !ok {
		return false
	}
	if v.maxLength, ok = schemaUsize(ts, schema, strMaxLength); !ok {
		return false
	}
	required, ok := schemaBool(ts, schema, strHostRequired)
	if !ok {
		return false
	}
	v.hostRequired = required.or(false)
	if !multi && !schemaOptText(ts, schema, strDefaultHost, &v.defaultHost) {
		return false
	}
	port, ok := schemaGet(ts, schema, strDefaultPort)
	if !ok {
		return false
	}
	if !port.IsNULL() {
		v.defaultPort.set = true
		if v.defaultPort.n, ok = extractU16(ts, port); !ok {
			return false
		}
	}
	if !schemaOptText(ts, schema, strDefaultPath, &v.defaultPath) {
		return false
	}
	preserve, ok := schemaOrConfigBool(ts, schema, config, strPreserveEmptyPath, strUrlPreserveEmptyPath)
	v.preserveEmptyPath = preserve.or(false)
	return ok
}

func schemaOptText(ts *TS, schema Value, key internedString, out *optText) bool {
	var ok bool
	out.s, out.set, ok = schemaStr(ts, schema, key)
	return ok
}

// buildAllowedSchemes is get_allowed_schemes. It sets the name too.
func (v *urlValidator) buildAllowedSchemes(ts *TS, schema Value, name string) bool {
	v.name = name
	list, ok := schemaList(ts, schema, strAllowedSchemes)
	if !ok || list.IsNULL() {
		return ok
	}
	if vm.PyList_Size(ts, list) == 0 {
		return raiseSchemaError(ts, "`allowed_schemes` should have length > 0")
	}
	v.allowedSchemes = map[string]struct{}{}
	var reprs []string
	// The repr of an item can run Python code, which can change the list.
	for i := 0; i < vm.PyList_Size(ts, list); i++ {
		item := vm.PyList_GetItemRef(ts, list, i)
		if item.IsNULL() {
			return false
		}
		scheme, ok := extractStr(ts, item)
		if !ok {
			return false
		}
		repr := vm.PyObject_Repr(ts, item)
		if repr.IsNULL() {
			return false
		}
		text, ok := strUTF8(ts, repr)
		if !ok {
			return false
		}
		reprs = append(reprs, text)
		v.allowedSchemes[scheme] = struct{}{}
	}
	v.expectedSchemes = expectedRepr(reprs)
	v.name = expectedName(reprs, name)
	return true
}

func (v *urlValidator) getName() string { return v.name }

func (v *urlValidator) validate(ts *TS, in input, st *validationState) (Value, *valError) {
	url, object, err := v.getURL(ts, in, st.strictOr(v.strict))
	if err != nil {
		return vm.NULL, err
	}
	if !object.IsNULL() {
		url = vm.ObjectOf[urlObject](object).url
	}
	changed, err := v.checkURL(ts, &url.lib, in)
	if err != nil {
		return vm.NULL, err
	}
	// Lax rather than strict, so that str wins over url in a union.
	st.floorExactness(exactnessLax)
	if !object.IsNULL() && !changed {
		return object, nil
	}
	if object = newURLObject(ts, class(ts, classUrl), &url); object.IsNULL() {
		return vm.NULL, errInternal
	}
	return object, nil
}

func (v *multiHostURLValidator) validate(ts *TS, in input, st *validationState) (Value, *valError) {
	url, object, err := v.getURL(ts, in, st.strictOr(v.strict))
	if err != nil {
		return vm.NULL, err
	}
	if !object.IsNULL() {
		url = vm.ObjectOf[multiHostUrlObject](object).url
	}
	changed, err := v.checkURL(ts, &url.ref.lib, in)
	if err != nil {
		return vm.NULL, err
	}
	// Lax rather than strict, so that str wins over url in a union.
	st.floorExactness(exactnessLax)
	if !object.IsNULL() && !changed {
		return object, nil
	}
	if object = newMultiHostURLObject(ts, class(ts, classMultiHostUrl), &url); object.IsNULL() {
		return vm.NULL, errInternal
	}
	return object, nil
}

// getURL is get_url: the URL of in, or the Url object that in is.
func (v *urlValidator) getURL(ts *TS, in input, strict bool) (pyURL, Value, *valError) {
	var s string
	switch {
	case in.kind == inputPython && isInstanceOf(ts, in.py, classUrl):
		// A URL that was parsed without strict has no syntax errors any more.
		return pyURL{}, in.py, v.checkLength(vm.ObjectOf[urlObject](in.py).text, in)
	case in.kind == inputPython && isInstanceOf(ts, in.py, classMultiHostUrl):
		s = vm.ObjectOf[multiHostUrlObject](in.py).url.text(false)
	default:
		var err *valError
		if s, err = urlText(ts, in, strict); err != nil {
			return pyURL{}, vm.NULL, err
		}
	}
	if err := v.checkLength(s, in); err != nil {
		return pyURL{}, vm.NULL, err
	}
	u, err := parseURL(ts, s, in, strict)
	if err != nil {
		return pyURL{}, vm.NULL, err
	}
	return pyURL{*u, needToPreserveEmptyPath(u, s, v.preserveEmptyPath)}, vm.NULL, nil
}

// getURL is get_url: the URL of in, or the MultiHostUrl object that in is.
func (v *multiHostURLValidator) getURL(ts *TS, in input, strict bool) (multiHostURL, Value, *valError) {
	if in.kind == inputPython && isInstanceOf(ts, in.py, classMultiHostUrl) {
		if v.maxLength >= 0 {
			if err := v.checkLength(vm.ObjectOf[multiHostUrlObject](in.py).url.text(false), in); err != nil {
				return multiHostURL{}, vm.NULL, err
			}
		}
		return multiHostURL{}, in.py, nil
	}
	if in.kind == inputPython && isInstanceOf(ts, in.py, classUrl) {
		o := vm.ObjectOf[urlObject](in.py)
		return multiHostURL{ref: o.url}, vm.NULL, v.checkLength(o.text, in)
	}
	s, err := urlText(ts, in, strict)
	if err != nil {
		return multiHostURL{}, vm.NULL, err
	}
	if err := v.checkLength(s, in); err != nil {
		return multiHostURL{}, vm.NULL, err
	}
	u, err := parseMultiHostURL(ts, s, in, strict, v.preserveEmptyPath)
	return u, vm.NULL, err
}

// urlText returns the text of an input that is not a URL.
func urlText(ts *TS, in input, strict bool) (string, *valError) {
	text, _, err := in.validateStr(ts, strict, false)
	if err != nil {
		if err.kind == internalErr {
			vm.X_PyErr_Clear(ts)
		}
		return "", newValError(errUrlType(), in)
	}
	return text.text(ts)
}

// checkLength is check_length. The length is that of the UTF-8.
func (v *urlValidator) checkLength(s string, in input) *valError {
	if v.maxLength >= 0 && len(s) > v.maxLength {
		return newValError(errUrlTooLong(v.maxLength), in)
	}
	return nil
}

// checkURL checks the scheme, and does what check_sub_defaults does: it checks
// host_required and puts the default host, port and path in where u has none.
// It reports whether it changed u.
func (v *urlValidator) checkURL(ts *TS, u *weburl.URL, in input) (changed bool, _ *valError) {
	if v.allowedSchemes != nil {
		if _, ok := v.allowedSchemes[u.Scheme()]; !ok {
			return false, newValError(errUrlScheme(v.expectedSchemes), in)
		}
	}
	if v.defaultHost.set || v.defaultPort.set || v.defaultPath.set {
		// Each default that u needs copies it.
		if n := len(u.String()); !vm.X_PyMem_Fits(3 * n) {
			vm.PyErr_NoMemory(ts)
			return false, errInternal
		}
	}
	if !u.HasHost() {
		if v.defaultHost.set {
			if err := u.SetHost(v.defaultHost.s); err != nil {
				return false, newValError(errUrlParsing(err.Error()), in)
			}
			changed = true
		} else if v.hostRequired {
			return false, newValError(errUrlParsing(weburl.EmptyHost.Error()), in)
		}
	}
	if v.defaultPort.set {
		if _, ok := u.Port(); !ok {
			if !u.SetPort(v.defaultPort.n, true) {
				return false, newValError(errUrlParsing(weburl.EmptyHost.Error()), in)
			}
			changed = true
		}
	}
	if v.defaultPath.set {
		if path := u.Path(); path == "" || path == "/" {
			u.SetPath(v.defaultPath.s)
			changed = true
		}
	}
	return changed, nil
}

const emptyInput = "input is empty"

// parseURL is parse_url. With strict, a syntax violation is an error.
func parseURL(ts *TS, s string, in input, strict bool) (*weburl.URL, *valError) {
	if s == "" {
		return nil, newValError(errUrlParsing(emptyInput), in)
	}
	var last weburl.SyntaxViolation
	var violation func(weburl.SyntaxViolation)
	if strict {
		violation = func(v weburl.SyntaxViolation) {
			// Credentials in a URL are no mistake here.
			if v != weburl.EmbeddedCredentials {
				last = v
			}
		}
	}
	u, err := weburl.ParseWithin(s, nil, violation, vm.X_PyMem_Fits)
	if err == weburl.OutOfMemory {
		vm.PyErr_NoMemory(ts)
		return nil, errInternal
	}
	if err != nil {
		return nil, newValError(errUrlParsing(err.Error()), in)
	}
	if last != 0 {
		return nil, newValError(errUrlSyntaxViolation(last.String()), in)
	}
	return u, nil
}

// placeholderScheme is NON_SPECIAL_PLACEHOLDER_SCHEME, with which the extra
// hosts of a URL whose scheme is not special are parsed.
const placeholderScheme = "x"

// parseMultiHostURL is parse_multihost_url.
func parseMultiHostURL(ts *TS, s string, in input, strict, preserveEmptyPath bool) (multiHostURL, *valError) {
	fail := func(message string) (multiHostURL, *valError) {
		return multiHostURL{}, newValError(errUrlParsing(message), in)
	}
	if s == "" {
		return fail(emptyInput)
	}
	// White space and control characters before the scheme.
	i := 0
	for i < len(s) && s[i] <= ' ' {
		i++
	}
	schemeStart := i
	for i < len(s) && isSchemeByte(s[i]) {
		i++
	}
	if i == schemeStart || i == len(s) || s[i] != ':' {
		return fail(weburl.RelativeUrlWithoutBase.Error())
	}
	special := weburl.IsSpecialScheme(strings.ToLower(s[schemeStart:i]))
	i++
	// Any number of slashes and backslashes.
	for i < len(s) && (s[i] == '/' || s[i] == '\\') {
		i++
	}
	prefix := s[:i]

	// The hosts, with their ports and credentials.
	var hosts []string
	start := i
hosts:
	for ; i < len(s); i++ {
		switch s[i] {
		case '\\':
			if special {
				break hosts
			}
		case '/', '?', '#':
			break hosts
		case ',':
			if start == i {
				return fail(weburl.EmptyHost.Error())
			}
			hosts = append(hosts, s[start:i])
			start = i + 1
		}
	}

	last := s
	if hosts != nil {
		if !vm.X_PyMem_Fits(len(s)) {
			vm.PyErr_NoMemory(ts)
			return multiHostURL{}, errInternal
		}
		last = prefix + s[start:]
	}
	ref, err := parseURL(ts, last, in, strict)
	if err != nil {
		return multiHostURL{}, err
	}
	u := multiHostURL{ref: pyURL{*ref, needToPreserveEmptyPath(ref, last, preserveEmptyPath)}}
	if hosts == nil {
		// The one host can be empty, for a default host.
		return u, nil
	}
	if !ref.HasHost() {
		return fail(weburl.EmptyHost.Error())
	}
	// The prefix can be long, so the other hosts get a short one: only a special
	// scheme can change a host or has a default port.
	extraPrefix := placeholderScheme + "://"
	if ref.IsSpecial() {
		extraPrefix = ref.Scheme() + "://"
	}
	u.extra = make([]weburl.URL, len(hosts))
	noHost := false
	for i, host := range hosts {
		if vm.X_Py_CheckVisit(ts) {
			return multiHostURL{}, errInternal
		}
		if !vm.X_PyMem_Fits(len(host)) {
			vm.PyErr_NoMemory(ts)
			return multiHostURL{}, errInternal
		}
		extra, err := parseURL(ts, extraPrefix+host, in, strict)
		if err != nil {
			return multiHostURL{}, err
		}
		u.extra[i] = *extra
		noHost = noHost || !extra.HasHost()
	}
	if noHost {
		return fail(weburl.EmptyHost.Error())
	}
	return u, nil
}

func isSchemeByte(c byte) bool {
	return 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' || c == '+' || c == '-' || c == '.'
}

// needToPreserveEmptyPath is need_to_preserve_empty_path: whether the parser
// made the path "/" of an empty path in s.
func needToPreserveEmptyPath(u *weburl.URL, s string, preserveEmptyPath bool) bool {
	if !preserveEmptyPath || u.Path() != "/" || !u.IsSpecial() {
		return false
	}
	_, rest, _ := strings.Cut(s, ":")
	rest = strings.TrimLeft(rest, "/")
	// The path starts at the first of these.
	i := strings.IndexAny(rest, "/?#")
	return i < 0 || rest[i] != '/'
}

// Translates src/url.rs: the classes Url and MultiHostUrl.

package pydantic

import (
	"math"
	"math/bits"
	"strconv"
	"strings"

	"github.com/i2y/orochi/internal/pydantic/weburl"
	"github.com/i2y/orochi/internal/vm"
)

// pyURL is PyUrl. It does not change once it is in an object.
type pyURL struct {
	lib weburl.URL
	// pathIsEmpty says to show the path as empty when it is "/": the parser
	// always makes "/" of an empty path, but the user may want to keep that.
	pathIsEmpty bool
}

// urlObject is an instance of Url.
type urlObject struct {
	vm.Object
	url pyURL
	// text is what serialized returns.
	//
	// orochi: the crate keeps it from the first use on; this has it from the
	// start, because it is the serialization itself unless the path is hidden.
	text string
}

// multiHostURL is PyMultiHostUrl.
type multiHostURL struct {
	// ref has the last host, and everything but the other hosts.
	ref pyURL
	// extra has a URL for each of the other hosts; nil is None.
	extra []weburl.URL
}

// multiHostUrlObject is an instance of MultiHostUrl.
type multiHostUrlObject struct {
	vm.Object
	url multiHostURL
}

// newURLObject makes an instance of t, which is Url or a subclass.
func newURLObject(ts *TS, t *vm.TypeObject, url *pyURL) Value {
	if url.hasEmptyPath() && !vm.X_PyMem_Fits(len(url.lib.String())) {
		return vm.PyErr_NoMemory(ts)
	}
	self := vm.PyType_GenericAlloc(ts, t, 0)
	if !self.IsNULL() {
		o := vm.ObjectOf[urlObject](self)
		o.url = *url
		o.text = url.serialized()
	}
	return self
}

// newMultiHostURLObject makes an instance of t, which is MultiHostUrl or a
// subclass.
func newMultiHostURLObject(ts *TS, t *vm.TypeObject, url *multiHostURL) Value {
	self := vm.PyType_GenericAlloc(ts, t, 0)
	if !self.IsNULL() {
		vm.ObjectOf[multiHostUrlObject](self).url = *url
	}
	return self
}

// hasEmptyPath is has_empty_path: whether the path is to be shown as empty.
func (u *pyURL) hasEmptyPath() bool { return u.pathIsEmpty && u.lib.Path() == "/" }

// serialized returns the URL as text, without the "/" that stands for an empty
// path.
func (u *pyURL) serialized() string {
	s := u.lib.String()
	if u.hasEmptyPath() {
		start, end := u.lib.PathRange()
		return s[:start] + s[end:]
	}
	return s
}

func (u *pyURL) path() Value {
	path := u.lib.Path()
	if path == "" || path == "/" && u.pathIsEmpty {
		return vm.Py_None
	}
	return vm.PyUnicode_FromString(path)
}

func (u *pyURL) unicodeString() string { return unicodeURL(u.serialized(), &u.lib) }

func (u *pyURL) queryParams(ts *TS) Value {
	list := vm.ValueOf(vm.PyList_New(0))
	query, _ := u.lib.Query()
	for {
		name, value, rest, ok := weburl.NextQueryPair(query)
		if !ok {
			return list
		}
		query = rest
		if vm.X_Py_CheckVisit(ts) || vm.PyList_Append(ts, list, vm.PyTuple_Pack(vm.PyUnicode_FromString(name), vm.PyUnicode_FromString(value))) < 0 {
			return vm.NULL
		}
	}
}

// text returns the URL with all its hosts. unicode says to decode the Punycode
// in them.
func (u *multiHostURL) text(unicode bool) string {
	full := u.ref.serialized()
	if unicode {
		full = unicodeURL(full, &u.ref.lib)
	}
	if u.extra == nil {
		return full
	}
	scheme := u.ref.lib.Scheme()
	hostOffset := len(scheme) + len("://")
	// A special URL has a trailing slash, another one does not.
	sub := 0
	if weburl.IsSpecialScheme(scheme) {
		sub = 1
	}
	size := len(full)
	for i := range u.extra {
		size += len(u.extra[i].String()) + 1
	}
	var b strings.Builder
	b.Grow(size)
	b.WriteString(full[:hostOffset])
	for i := range u.extra {
		extra := &u.extra[i]
		s := extra.String()
		if unicode {
			s = unicodeURL(s, extra)
		}
		// The extra URLs do not always have the scheme of the main one, see
		// parseMultiHostURL.
		b.WriteString(s[len(extra.Scheme())+len("://") : len(s)-sub])
		b.WriteByte(',')
	}
	b.WriteString(full[hostOffset:])
	return b.String()
}

const punycodePrefix = "xn--"

// unicodeURL is unicode_url: serialized with the Punycode of the host of u
// decoded. As in the crate, the decoded host replaces the text after "://",
// also when that is a username.
func unicodeURL(serialized string, u *weburl.URL) string {
	if !isPunycodeDomain(u) {
		return serialized
	}
	domain, _ := u.Host()
	decoded, ok := decodePunycode(domain)
	if !ok {
		return serialized
	}
	start := len(u.Scheme()) + len("://")
	return serialized[:start] + decoded + serialized[start+len(domain):]
}

func decodePunycode(domain string) (string, bool) {
	var b strings.Builder
	b.Grow(len(domain))
	for i, more := 0, true; more; i++ {
		var chunk string
		chunk, domain, more = strings.Cut(domain, ".")
		if i != 0 {
			b.WriteByte('.')
		}
		if stripped, found := strings.CutPrefix(chunk, punycodePrefix); found {
			decoded, ok := weburl.DecodePunycode(stripped)
			if !ok {
				return "", false
			}
			chunk = decoded
		}
		b.WriteString(chunk)
	}
	return b.String(), true
}

func isPunycodeDomain(u *weburl.URL) bool {
	if u.HostKind() != weburl.HostDomain || !u.IsSpecial() {
		return false
	}
	domain, _ := u.Host()
	return strings.HasPrefix(domain, punycodePrefix) || strings.Contains(domain, "."+punycodePrefix)
}

func unicodeHost(u *weburl.URL) Value {
	host, ok := u.Host()
	if ok && isPunycodeDomain(u) {
		host, ok = decodePunycode(host)
	}
	return optString(host, ok)
}

// optString converts an Option<&str>.
func optString(s string, ok bool) Value {
	if !ok {
		return vm.Py_None
	}
	return vm.PyUnicode_FromString(s)
}

func urlUsername(u *weburl.URL) Value {
	name := u.Username()
	return optString(name, name != "")
}

func urlPort(u *weburl.URL) Value {
	port, ok := u.PortOrKnownDefault()
	if !ok {
		return vm.Py_None
	}
	return vm.PyLong_FromLong(int64(port))
}

/* ----- the hash */

// rustHasher is DefaultHasher: SipHash-1-3 with a key of zeros. A Url has the
// same hash in every process, as in the crate.
type rustHasher struct {
	v0, v1, v2, v3 uint64
	tail           uint64 // the bytes that do not fill a word yet
	length         int
}

func newRustHasher() rustHasher {
	return rustHasher{v0: 0x736f6d6570736575, v1: 0x646f72616e646f6d, v2: 0x6c7967656e657261, v3: 0x7465646279746573}
}

func (h *rustHasher) round() {
	h.v0 += h.v1
	h.v1 = bits.RotateLeft64(h.v1, 13) ^ h.v0
	h.v0 = bits.RotateLeft64(h.v0, 32)
	h.v2 += h.v3
	h.v3 = bits.RotateLeft64(h.v3, 16) ^ h.v2
	h.v0 += h.v3
	h.v3 = bits.RotateLeft64(h.v3, 21) ^ h.v0
	h.v2 += h.v1
	h.v1 = bits.RotateLeft64(h.v1, 17) ^ h.v2
	h.v2 = bits.RotateLeft64(h.v2, 32)
}

func (h *rustHasher) word(m uint64) {
	h.v3 ^= m
	h.round()
	h.v0 ^= m
}

func (h *rustHasher) byte(b byte) {
	h.tail |= uint64(b) << (h.length % 8 * 8)
	h.length++
	if h.length%8 == 0 {
		h.word(h.tail)
		h.tail = 0
	}
}

func (h *rustHasher) string(s string) {
	shift := h.length % 8 * 8
	for ; len(s) >= 8; s = s[8:] {
		m := uint64(s[0]) | uint64(s[1])<<8 | uint64(s[2])<<16 | uint64(s[3])<<24 |
			uint64(s[4])<<32 | uint64(s[5])<<40 | uint64(s[6])<<48 | uint64(s[7])<<56
		h.word(h.tail | m<<shift)
		h.tail = m >> (64 - shift)
		h.length += 8
	}
	for i := range len(s) {
		h.byte(s[i])
	}
	h.byte(0xff) // what Rust hashes after a str
}

func (h *rustHasher) usize(n int) {
	for i := range 8 {
		h.byte(byte(uint64(n) >> (8 * i)))
	}
}

// finish returns the hash as __hash__ does.
func (h *rustHasher) finish() vm.Py_hash_t {
	h.word(h.tail | uint64(h.length)<<56)
	h.v2 ^= 0xff
	h.round()
	h.round()
	h.round()
	n := vm.Py_hash_t(h.v0 ^ h.v1 ^ h.v2 ^ h.v3)
	if n == -1 {
		n = -2
	}
	return n
}

func (u *pyURL) hash(h *rustHasher) {
	h.string(u.lib.String())
	if u.hasEmptyPath() {
		h.byte(1)
	} else {
		h.byte(0)
	}
}

func hashURL(_ *TS, self Value) vm.Py_hash_t {
	h := newRustHasher()
	vm.ObjectOf[urlObject](self).url.hash(&h)
	return h.finish()
}

func hashMultiHostURL(_ *TS, self Value) vm.Py_hash_t {
	u := &vm.ObjectOf[multiHostUrlObject](self).url
	h := newRustHasher()
	u.ref.hash(&h)
	if u.extra == nil {
		h.usize(0)
		return h.finish()
	}
	h.usize(1)
	h.usize(len(u.extra))
	for i := range u.extra {
		h.string(u.extra[i].String())
	}
	return h.finish()
}

/* ----- the classes */

// urlTextSignature is what Python shows as the signature of both classes.
const urlTextSignature = "(url, *, preserve_empty_path=False)"

func init() {
	registerClass(classUrl, &classSpec{
		name:          "Url",
		subclass:      true,
		basicsize:     144,
		layout:        vm.LayoutOf[urlObject](0),
		textSignature: urlTextSignature,
		slots: func(t *vm.TypeObject) {
			t.TpNew = newURL
			t.TpStr = urlStr
			t.TpRepr = func(_ *TS, self Value) Value {
				return vm.PyUnicode_FromString("Url('" + vm.ObjectOf[urlObject](self).text + "')")
			}
			t.TpHash = hashURL
			t.OwnSlots().NbBool = alwaysTrue
			t.TpRichcompare = func(ts *TS, self, other Value, op int) Value {
				if !isInstanceOf(ts, other, classUrl) {
					return vm.Py_NotImplemented
				}
				return compareStrings(vm.ObjectOf[urlObject](self).text, vm.ObjectOf[urlObject](other).text, op)
			}
			t.TpMethods = []vm.PyMethodDef{
				noargs("unicode_host", func(_ *TS, self Value) Value { return unicodeHost(&vm.ObjectOf[urlObject](self).url.lib) }),
				noargs("query_params", func(ts *TS, self Value) Value { return vm.ObjectOf[urlObject](self).url.queryParams(ts) }),
				noargs("unicode_string", func(_ *TS, self Value) Value {
					return vm.PyUnicode_FromString(vm.ObjectOf[urlObject](self).url.unicodeString())
				}),
				{MlName: "__deepcopy__", MlFlags: vm.METH_FASTCALL | vm.METH_KEYWORDS, MlMeth: vm.MethFastcallKw(deepcopyURL),
					MlDoc: "__deepcopy__($self, _memo, /)\n--\n\n"},
				noargs("__getnewargs__", func(ts *TS, self Value) Value { return vm.PyTuple_Pack(urlStr(ts, self)) }),
				{MlName: "build", MlFlags: vm.METH_FASTCALL | vm.METH_KEYWORDS | vm.METH_CLASS, MlMeth: vm.MethFastcallKw(buildURL),
					MlDoc: "build($cls, *, scheme, host, username=None, password=None, port=None, path=None, query=None, fragment=None)\n--\n\n"},
			}
			t.TpGetset = []vm.PyGetSetDef{
				getter("scheme", func(u *urlObject) Value { return vm.PyUnicode_FromString(u.url.lib.Scheme()) }),
				getter("username", func(u *urlObject) Value { return urlUsername(&u.url.lib) }),
				getter("password", func(u *urlObject) Value { return optString(u.url.lib.Password()) }),
				getter("host", func(u *urlObject) Value { return optString(u.url.lib.Host()) }),
				getter("port", func(u *urlObject) Value { return urlPort(&u.url.lib) }),
				getter("path", func(u *urlObject) Value { return u.url.path() }),
				getter("query", func(u *urlObject) Value { return optString(u.url.lib.Query()) }),
				getter("fragment", func(u *urlObject) Value { return optString(u.url.lib.Fragment()) }),
			}
		},
	})
	registerClass(classMultiHostUrl, &classSpec{
		name:          "MultiHostUrl",
		subclass:      true,
		basicsize:     168,
		layout:        vm.LayoutOf[multiHostUrlObject](0),
		textSignature: urlTextSignature,
		slots: func(t *vm.TypeObject) {
			t.TpNew = newMultiHostURL
			t.TpStr = multiHostURLStr
			t.TpRepr = func(_ *TS, self Value) Value {
				return vm.PyUnicode_FromString("MultiHostUrl('" + vm.ObjectOf[multiHostUrlObject](self).url.text(false) + "')")
			}
			t.TpHash = hashMultiHostURL
			t.OwnSlots().NbBool = alwaysTrue
			t.TpRichcompare = func(ts *TS, self, other Value, op int) Value {
				if !isInstanceOf(ts, other, classMultiHostUrl) {
					return vm.Py_NotImplemented
				}
				a, b := vm.ObjectOf[multiHostUrlObject](self), vm.ObjectOf[multiHostUrlObject](other)
				return compareStrings(a.url.text(true), b.url.text(true), op)
			}
			t.TpMethods = []vm.PyMethodDef{
				noargs("hosts", multiHostURLHosts),
				noargs("query_params", func(ts *TS, self Value) Value {
					return vm.ObjectOf[multiHostUrlObject](self).url.ref.queryParams(ts)
				}),
				noargs("unicode_string", func(_ *TS, self Value) Value {
					return vm.PyUnicode_FromString(vm.ObjectOf[multiHostUrlObject](self).url.text(true))
				}),
				{MlName: "__deepcopy__", MlFlags: vm.METH_FASTCALL | vm.METH_KEYWORDS, MlMeth: vm.MethFastcallKw(deepcopyMultiHostURL),
					MlDoc: "__deepcopy__($self, _memo)\n--\n\n"},
				noargs("__getnewargs__", func(ts *TS, self Value) Value { return vm.PyTuple_Pack(multiHostURLStr(ts, self)) }),
				{MlName: "build", MlFlags: vm.METH_FASTCALL | vm.METH_KEYWORDS | vm.METH_CLASS, MlMeth: vm.MethFastcallKw(buildMultiHostURL),
					MlDoc: "build($cls, *, scheme, hosts=None, path=None, query=None, fragment=None, host=None, username=None, password=None, port=None)\n--\n\n"},
			}
			t.TpGetset = []vm.PyGetSetDef{
				getter("scheme", func(u *multiHostUrlObject) Value { return vm.PyUnicode_FromString(u.url.ref.lib.Scheme()) }),
				getter("path", func(u *multiHostUrlObject) Value { return u.url.ref.path() }),
				getter("query", func(u *multiHostUrlObject) Value { return optString(u.url.ref.lib.Query()) }),
				getter("fragment", func(u *multiHostUrlObject) Value { return optString(u.url.ref.lib.Fragment()) }),
			}
		},
	})
}

func alwaysTrue(*TS, Value) int { return 1 } // an empty string is not a URL

func urlStr(_ *TS, self Value) Value {
	return vm.PyUnicode_FromString(vm.ObjectOf[urlObject](self).text)
}

func multiHostURLStr(_ *TS, self Value) Value {
	return vm.PyUnicode_FromString(vm.ObjectOf[multiHostUrlObject](self).url.text(false))
}

func compareStrings(a, b string, op int) Value {
	return vm.Py_RETURN_RICHCOMPARE(strings.Compare(a, b), 0, op)
}

func deepcopyURL(ts *TS, self Value, args []Value, kwnames *vm.TupleObject) Value {
	var a [1]Value
	if !urlDeepcopy.parse(ts, args, kwnames, a[:]) {
		return vm.NULL
	}
	return newURLObject(ts, class(ts, classUrl), &vm.ObjectOf[urlObject](self).url)
}

func deepcopyMultiHostURL(ts *TS, self Value, args []Value, kwnames *vm.TupleObject) Value {
	var a [1]Value
	if !multiHostURLDeepcopy.parse(ts, args, kwnames, a[:]) {
		return vm.NULL
	}
	if !vm.PyDict_Check(a[0]) {
		notInstance(ts, a[0], "dict")
		argumentError(ts, "_memo")
		return vm.NULL
	}
	return newMultiHostURLObject(ts, class(ts, classMultiHostUrl), &vm.ObjectOf[multiHostUrlObject](self).url)
}

func multiHostURLHosts(ts *TS, self Value) Value {
	u := &vm.ObjectOf[multiHostUrlObject](self).url
	list := vm.ValueOf(vm.PyList_New(0))
	for i := range u.extra {
		if vm.X_Py_CheckVisit(ts) || !appendHost(ts, list, &u.extra[i]) {
			return vm.NULL
		}
	}
	if (u.extra != nil || u.ref.lib.HasHost()) && !appendHost(ts, list, &u.ref.lib) {
		return vm.NULL
	}
	return list
}

// appendHost appends what host_to_dict makes of u to list.
func appendHost(ts *TS, list Value, u *weburl.URL) bool {
	d := vm.PyDict_New()
	return vm.PyDict_SetItem(ts, d, strUsername.value(ts), urlUsername(u)) == 0 &&
		vm.PyDict_SetItem(ts, d, strPassword.value(ts), optString(u.Password())) == 0 &&
		vm.PyDict_SetItem(ts, d, strHost.value(ts), optString(u.Host())) == 0 &&
		vm.PyDict_SetItem(ts, d, strPort.value(ts), urlPort(u)) == 0 &&
		vm.PyList_Append(ts, list, d) == 0
}

/* ----- the arguments */

var (
	urlNew = signature{
		function: "Url.__new__", positional: []string{"url"}, required: 1, keywordOnly: []string{"preserve_empty_path"},
	}
	multiHostURLNew = signature{
		function: "MultiHostUrl.__new__", positional: []string{"url"}, required: 1, keywordOnly: []string{"preserve_empty_path"},
	}
	urlDeepcopy = signature{
		function: "Url.__deepcopy__", positional: []string{"_memo"}, positionalOnly: 1, required: 1,
	}
	multiHostURLDeepcopy = signature{
		function: "MultiHostUrl.__deepcopy__", positional: []string{"_memo"}, required: 1,
	}
	urlBuild = signature{
		function:        "Url.build",
		keywordOnly:     []string{"scheme", "host", "username", "password", "port", "path", "query", "fragment"},
		keywordRequired: []string{"scheme", "host"},
	}
	multiHostURLBuild = signature{
		function:        "MultiHostUrl.build",
		keywordOnly:     []string{"scheme", "hosts", "path", "query", "fragment", "host", "username", "password", "port"},
		keywordRequired: []string{"scheme"},
	}
)

// newURL is PyUrl::py_new.
func newURL(ts *TS, t *vm.TypeObject, args *vm.TupleObject, kwds *vm.DictObject) Value {
	var a [2]Value
	if !urlNew.parseTuple(ts, args, kwds, a[:]) {
		return vm.NULL
	}
	preserve, ok := argBool(ts, a[1], "preserve_empty_path", false)
	if !ok {
		return vm.NULL
	}
	v := simpleURLValidator("url", preserve)
	url, object, err := v.getURL(ts, pythonInput(a[0]), false)
	if err != nil {
		return raiseValError(ts, vm.PyUnicode_FromString(v.name), inputPython, err, nil, false, false)
	}
	if !object.IsNULL() {
		url = vm.ObjectOf[urlObject](object).url
	}
	return newURLObject(ts, t, &url)
}

// newMultiHostURL is PyMultiHostUrl::py_new.
func newMultiHostURL(ts *TS, t *vm.TypeObject, args *vm.TupleObject, kwds *vm.DictObject) Value {
	var a [2]Value
	if !multiHostURLNew.parseTuple(ts, args, kwds, a[:]) {
		return vm.NULL
	}
	preserve, ok := argBool(ts, a[1], "preserve_empty_path", false)
	if !ok {
		return vm.NULL
	}
	v := multiHostURLValidator{simpleURLValidator("multi-host-url", preserve)}
	url, object, err := v.getURL(ts, pythonInput(a[0]), false)
	if err != nil {
		return raiseValError(ts, vm.PyUnicode_FromString(v.name), inputPython, err, nil, false, false)
	}
	if !object.IsNULL() {
		url = vm.ObjectOf[multiHostUrlObject](object).url
	}
	return newMultiHostURLObject(ts, t, &url)
}

// optText is an Option<String>.
type optText struct {
	s   string
	set bool
}

// optPort is an Option<u16>.
type optPort struct {
	n   uint16
	set bool
}

// extractOptText is extract::<Option<String>>; NULL is None too.
func extractOptText(ts *TS, v Value) (optText, bool) {
	if v = argOpt(v); v.IsNULL() {
		return optText{}, true
	}
	s, ok := extractStr(ts, v)
	return optText{s, true}, ok
}

// extractOptPort is extract::<Option<u16>>; NULL is None too.
func extractOptPort(ts *TS, v Value) (optPort, bool) {
	if v = argOpt(v); v.IsNULL() {
		return optPort{}, true
	}
	n, ok := extractU16(ts, v)
	return optPort{n, true}, ok
}

// extractU16 is extract::<u16>.
func extractU16(ts *TS, v Value) (uint16, bool) {
	n, ok := extractI64(ts, v)
	switch {
	case !ok:
	case n < 0:
		vm.PyErr_SetString(ts, vm.PyExc_OverflowError, "number too small to fit in target type")
	case n > math.MaxUint16:
		vm.PyErr_SetString(ts, vm.PyExc_OverflowError, "number too large to fit in target type")
	default:
		return uint16(n), true
	}
	return 0, false
}

/* ----- build */

// urlHostParts is UrlHostParts.
type urlHostParts struct {
	username, password, host optText
	port                     optPort
}

// isEmpty is is_empty, which does not look at the username.
func (p *urlHostParts) isEmpty() bool { return !p.host.set && !p.password.set && !p.port.set }

func (p *urlHostParts) writeTo(b *strings.Builder) {
	b.WriteString(p.username.s)
	if p.password.set {
		b.WriteByte(':')
		b.WriteString(p.password.s)
	}
	if p.username.set || p.password.set {
		b.WriteByte('@')
	}
	b.WriteString(p.host.s)
	if p.port.set {
		b.WriteByte(':')
		b.WriteString(strconv.Itoa(int(p.port.n)))
	}
}

// urlTail is what follows the hosts.
type urlTail struct{ path, query, fragment optText }

func (t *urlTail) writeTo(b *strings.Builder) {
	write := func(mark byte, text optText) {
		if text.set {
			b.WriteByte(mark)
			b.WriteString(text.s)
		}
	}
	write('/', t.path)
	write('?', t.query)
	write('#', t.fragment)
}

// argText is an argument that is an Option<&str>, and where to put it.
type argText struct {
	name  string
	value Value
	out   *optText
}

// argTexts converts args in their order.
func argTexts(ts *TS, args ...argText) bool {
	for _, a := range args {
		var ok bool
		if *a.out, ok = extractOptText(ts, a.value); !ok {
			return argumentError(ts, a.name)
		}
	}
	return true
}

func argPort(ts *TS, v Value, out *optPort) bool {
	var ok bool
	if *out, ok = extractOptPort(ts, v); !ok {
		return argumentError(ts, "port")
	}
	return true
}

// callWithURL makes an instance of cls, on which build was called.
func callWithURL(ts *TS, cls Value, b *strings.Builder) Value {
	return vm.PyObject_CallOneArg(ts, cls, vm.PyUnicode_FromString(b.String()))
}

func buildURL(ts *TS, cls Value, args []Value, kwnames *vm.TupleObject) Value {
	var a [8]Value
	if !urlBuild.parse(ts, args, kwnames, a[:]) {
		return vm.NULL
	}
	scheme, ok := argStr(ts, a[0], "scheme")
	if !ok {
		return vm.NULL
	}
	host, ok := argStr(ts, a[1], "host")
	if !ok {
		return vm.NULL
	}
	p := urlHostParts{host: optText{host, true}}
	var t urlTail
	if !argTexts(ts, argText{"username", a[2], &p.username}, argText{"password", a[3], &p.password}) ||
		!argPort(ts, a[4], &p.port) ||
		!argTexts(ts, argText{"path", a[5], &t.path}, argText{"query", a[6], &t.query}, argText{"fragment", a[7], &t.fragment}) {
		return vm.NULL
	}
	var b strings.Builder
	b.WriteString(scheme)
	b.WriteString("://")
	p.writeTo(&b)
	t.writeTo(&b)
	return callWithURL(ts, cls, &b)
}

func buildMultiHostURL(ts *TS, cls Value, args []Value, kwnames *vm.TupleObject) Value {
	var a [9]Value
	if !multiHostURLBuild.parse(ts, args, kwnames, a[:]) {
		return vm.NULL
	}
	scheme, ok := argStr(ts, a[0], "scheme")
	if !ok {
		return vm.NULL
	}
	var hosts []urlHostParts
	hasHosts := false
	if v := argOpt(a[1]); !v.IsNULL() {
		hasHosts = true
		if hosts, ok = extractHostParts(ts, v); !ok {
			argumentError(ts, "hosts")
			return vm.NULL
		}
	}
	var t urlTail
	var p urlHostParts
	if !argTexts(ts, argText{"path", a[2], &t.path}, argText{"query", a[3], &t.query}, argText{"fragment", a[4], &t.fragment},
		argText{"host", a[5], &p.host}, argText{"username", a[6], &p.username}, argText{"password", a[7], &p.password}) ||
		!argPort(ts, a[8], &p.port) {
		return vm.NULL
	}

	var b strings.Builder
	b.WriteString(scheme)
	b.WriteString("://")
	switch {
	case hasHosts && (p.host.set || p.username.set || p.password.set || p.port.set):
		vm.PyErr_SetString(ts, vm.PyExc_ValueError, "expected one of `hosts` or singular values to be set.")
		return vm.NULL
	case hasHosts:
		for i := range hosts {
			if hosts[i].isEmpty() {
				vm.PyErr_SetString(ts, vm.PyExc_ValueError, "expected one of 'host', 'username', 'password' or 'port' to be set")
				return vm.NULL
			}
			if i != 0 {
				b.WriteByte(',')
			}
			hosts[i].writeTo(&b)
		}
	case p.host.set:
		p.writeTo(&b)
	default:
		vm.PyErr_SetString(ts, vm.PyExc_ValueError, "expected either `host` or `hosts` to be set")
		return vm.NULL
	}
	t.writeTo(&b)
	return callWithURL(ts, cls, &b)
}

// extractHostParts is extract::<Vec<UrlHostParts>>.
func extractHostParts(ts *TS, v Value) ([]urlHostParts, bool) {
	if vm.PyUnicode_Check(v) {
		vm.PyErr_SetString(ts, vm.PyExc_TypeError, "Can't extract `str` to `Vec`")
		return nil, false
	}
	if !vm.PyList_Check(v) && !vm.PyTuple_Check(v) {
		sequence := vm.PyImport_ImportModuleAttrString(ts, "collections.abc", "Sequence")
		if sequence.IsNULL() {
			return nil, false
		}
		is := vm.PyObject_IsInstance(ts, v, sequence)
		if is < 0 {
			// PyO3 reports the exception and takes v for something else.
			vm.PyErr_WriteUnraisable(ts, v)
		}
		if is <= 0 {
			notInstance(ts, v, "Sequence")
			return nil, false
		}
	}
	it := vm.PyObject_GetIter(ts, v)
	if it.IsNULL() {
		return nil, false
	}
	var hosts []urlHostParts
	for {
		item := vm.PyIter_Next(ts, it)
		if item.IsNULL() {
			return hosts, vm.PyErr_Occurred(ts) == nil
		}
		var p urlHostParts
		if !p.extract(ts, item) {
			return nil, false
		}
		hosts = append(hosts, p)
	}
}

func (p *urlHostParts) extract(ts *TS, item Value) bool {
	if !vm.PyDict_Check(item) {
		notInstance(ts, item, "dict")
		return false
	}
	text := func(key internedString, out *optText) bool {
		v, ok := schemaGet(ts, item, key)
		if ok {
			*out, ok = extractOptText(ts, v)
		}
		return ok
	}
	if !text(strUsername, &p.username) || !text(strPassword, &p.password) || !text(strHost, &p.host) {
		return false
	}
	port, ok := schemaGet(ts, item, strPort)
	if ok {
		p.port, ok = extractOptPort(ts, port)
	}
	return ok
}

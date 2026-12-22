//go:build darwin || linux

// The functions of the _locale module that call libintl (see
// localemodule.go), which the C library of linux has, and what they need of
// libintl: from the manual pages gettext(3), textdomain(3),
// bindtextdomain(3) and bind_textdomain_codeset(3), and from the module of
// CPython that finds and reads the same catalogs (Lib/gettext.py: find,
// _expand_lang and GNUTranslations._parse).
//
// orochi:
//   - The state of libintl is the run's, as its locale is.
//   - A translation is decoded from the charset that its catalog names,
//     where C converts it to the codeset of LC_CTYPE (or to the one of
//     bind_textdomain_codeset()) and Python decodes that. The results differ
//     only where that codeset lacks a character of the translation.
//   - A sandboxed program finds no catalogs: the C library's functions read
//     files that its audit hooks do not see.

package vm

import (
	"encoding/binary"
	"os"
	"strings"
	"sync"
)

const (
	libc_default_domain  = "messages"
	libc_default_dirname = "/usr/share/locale"
)

// libc_catalog is a loaded message catalog.
type libc_catalog struct {
	messages map[string]string
	charset  string
}

// libc_libintl_state is the state of libintl: the current domain, the
// directories and codesets of the domains, and the catalogs by file name
// (nil for a file that is none).
type libc_libintl_state struct {
	sync.Mutex
	domain   string
	dirs     map[string]string
	codesets map[string]string
	catalogs map[string]*libc_catalog
}

// textdomain is textdomain(domainname).
func (st *libc_libintl_state) textdomain(domain *string) string {
	st.Lock()
	defer st.Unlock()
	if domain != nil {
		st.domain = *domain
	}
	if st.domain == "" {
		st.domain = libc_default_domain
	}
	return st.domain
}

// bindtextdomain is bindtextdomain(domainname, dirname).
func (st *libc_libintl_state) bindtextdomain(domain string, dirname *string) string {
	st.Lock()
	defer st.Unlock()
	if dirname != nil {
		if st.dirs == nil {
			st.dirs = make(map[string]string)
		}
		st.dirs[domain] = *dirname
	}
	if dir, ok := st.dirs[domain]; ok {
		return dir
	}
	return libc_default_dirname
}

// bind_textdomain_codeset is bind_textdomain_codeset(domainname, codeset):
// false is NULL.
func (st *libc_libintl_state) bind_textdomain_codeset(domain string, codeset *string) (string, bool) {
	if domain == "" {
		return "", false
	}
	st.Lock()
	defer st.Unlock()
	if codeset != nil {
		if st.codesets == nil {
			st.codesets = make(map[string]string)
		}
		st.codesets[domain] = *codeset
	}
	bound, ok := st.codesets[domain]
	return bound, ok
}

// catalog returns the catalog of the file, nil if it is none.
func (st *libc_libintl_state) catalog(file string) *libc_catalog {
	st.Lock()
	defer st.Unlock()
	catalog, ok := st.catalogs[file]
	if !ok {
		if data, err := os.ReadFile(file); err == nil {
			catalog = libc_parse_catalog(data)
		}
		if st.catalogs == nil {
			st.catalogs = make(map[string]*libc_catalog)
		}
		st.catalogs[file] = catalog
	}
	return catalog
}

// libc_expand_lang returns the names that a catalog of the locale loc can
// have, the most specific first (_expand_lang of Lib/gettext.py). orochi: it
// does not normalize loc (locale.normalize).
func libc_expand_lang(loc string) []string {
	const (
		COMPONENT_CODESET   = 1 << 0
		COMPONENT_TERRITORY = 1 << 1
		COMPONENT_MODIFIER  = 1 << 2
	)
	// split up the locale into its base components
	mask := 0
	cut := func(sep string, component int) (part string) {
		if pos := strings.Index(loc, sep); pos >= 0 {
			loc, part = loc[:pos], loc[pos:]
			mask |= component
		}
		return part
	}
	modifier := cut("@", COMPONENT_MODIFIER)
	codeset := cut(".", COMPONENT_CODESET)
	territory := cut("_", COMPONENT_TERRITORY)
	var ret []string
	for i := mask; i >= 0; i-- {
		if i&^mask != 0 {
			continue
		}
		// if all components for this combo exist ...
		val := loc
		if i&COMPONENT_TERRITORY != 0 {
			val += territory
		}
		if i&COMPONENT_CODESET != 0 {
			val += codeset
		}
		if i&COMPONENT_MODIFIER != 0 {
			val += modifier
		}
		ret = append(ret, val)
	}
	return ret
}

// libc_parse_catalog reads a .mo file (GNUTranslations._parse of
// Lib/gettext.py): the translations by message, both up to their first
// null, which is before the plural forms, and the charset of the header.
func libc_parse_catalog(buf []byte) *libc_catalog {
	// Magic number of .mo files
	const LE_MAGIC = 0x950412de
	if len(buf) < 20 {
		return nil
	}
	// Are we big endian or little endian?
	var order binary.ByteOrder = binary.LittleEndian
	if order.Uint32(buf) != LE_MAGIC {
		order = binary.BigEndian
		if order.Uint32(buf) != LE_MAGIC {
			return nil
		}
	}
	version, msgcount := order.Uint32(buf[4:]), int(order.Uint32(buf[8:]))
	masteridx, transidx := int(order.Uint32(buf[12:])), int(order.Uint32(buf[16:]))
	if major_version := version >> 16; major_version > 1 {
		return nil
	}
	str := func(idx int) (string, bool) {
		if idx+8 > len(buf) {
			return "", false
		}
		length, off := int(order.Uint32(buf[idx:])), int(order.Uint32(buf[idx+4:]))
		if off+length > len(buf) {
			return "", false
		}
		s := string(buf[off : off+length])
		return s[:strlen(s)], true
	}

	// Now put all messages from the .mo file buffer into the catalog
	// dictionary.
	catalog := &libc_catalog{messages: make(map[string]string)}
	for range msgcount {
		msg, ok1 := str(masteridx)
		tmsg, ok2 := str(transidx)
		if !ok1 || !ok2 {
			return nil
		}
		catalog.messages[msg] = tmsg
		// advance to next entry in the seek tables
		masteridx += 8
		transidx += 8
	}
	// See if we're looking at GNU .mo conventions for metadata
	for _, item := range strings.Split(catalog.messages[""], "\n") {
		k, v, _ := strings.Cut(item, ":")
		if strings.EqualFold(strings.TrimSpace(k), "content-type") {
			if _, charset, ok := strings.Cut(v, "charset="); ok {
				catalog.charset = strings.TrimSpace(charset)
			}
		}
	}
	return catalog
}

// libc_dcgettext is dcgettext(domainname, msgid, category).
func libc_dcgettext(ts *ThreadState, st *libc_libintl_state, domain *string, msgid string, category lc_category) Value {
	untranslated := func() Value { return PyUnicode_DecodeLocale(ts, msgid, cstring{}) }
	if !libc_valid_category(category) || category == LC_ALL || ts.interp.sandbox != nil {
		return untranslated()
	}
	locale := libc_current_locale(ts).names[category]
	if locale == "C" {
		return untranslated()
	}
	name := ""
	if domain != nil {
		name = *domain
	} else {
		name = st.textdomain(nil)
	}
	languages := []string{locale}
	if rt := libc_locale_runtime(ts); rt != nil {
		if list, ok := getenv(rt.environ, "LANGUAGE"); ok && list != "" {
			languages = strings.Split(list, ":")
		}
	}
	dir := st.bindtextdomain(name, nil)
	for _, language := range languages {
		if language == "C" || language == "POSIX" {
			break
		}
		if language == "" || strings.Contains(language, "/") {
			continue
		}
		for _, l := range libc_expand_lang(language) {
			catalog := st.catalog(dir + "/" + l + "/" + libc_categories[category] + "/" + name + ".mo")
			if catalog == nil {
				continue
			}
			msg, ok := catalog.messages[msgid]
			if !ok || msg == "" && msgid != "" {
				continue
			}
			if catalog.charset == "" {
				return PyUnicode_DecodeLocale(ts, msg, cstring{})
			}
			decoded := PyUnicode_Decode(ts, msg, cstr(catalog.charset), cstring{})
			if decoded.IsNULL() {
				PyErr_Clear(ts)
				return untranslated()
			}
			return decoded
		}
	}
	return untranslated()
}

// libc_libintl_of returns the state of libintl of the run of ts.
func libc_libintl_of(ts *ThreadState) *libc_libintl_state {
	return &libc_locale_of(ts).gettext
}

// locale_string_arg converts arg, which must be a str, to a C string.
func locale_string_arg(ts *ThreadState, fname, displayname string, arg Value) (string, bool) {
	if !PyUnicode_Check(arg) {
		_PyArg_BadArgument(ts, fname, displayname, "str", arg)
		return "", false
	}
	return locale_string(ts, arg)
}

func _locale_gettext(ts *ThreadState, module, arg Value) Value {
	in, ok := locale_string_arg(ts, "gettext", "argument", arg)
	if !ok {
		return NULL
	}
	return libc_dcgettext(ts, libc_libintl_of(ts), nil, in, LC_MESSAGES)
}

func _locale_dgettext(ts *ThreadState, module Value, args []Value) Value {
	if !_PyArg_CheckPositional(ts, "dgettext", len(args), 2, 2) {
		return NULL
	}
	domain, ok := locale_string_or_none(ts, "dgettext", "argument 1", args[0])
	if !ok {
		return NULL
	}
	in, ok := locale_string_arg(ts, "dgettext", "argument 2", args[1])
	if !ok {
		return NULL
	}
	return libc_dcgettext(ts, libc_libintl_of(ts), domain, in, LC_MESSAGES)
}

func _locale_dcgettext(ts *ThreadState, module Value, args []Value) Value {
	if !_PyArg_CheckPositional(ts, "dcgettext", len(args), 3, 3) {
		return NULL
	}
	domain, ok := locale_string_or_none(ts, "dcgettext", "argument 1", args[0])
	if !ok {
		return NULL
	}
	msgid, ok := locale_string_arg(ts, "dcgettext", "argument 2", args[1])
	if !ok {
		return NULL
	}
	category := PyLong_AsInt(ts, args[2])
	if category == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	return libc_dcgettext(ts, libc_libintl_of(ts), domain, msgid, lc_category(category))
}

func _locale_textdomain(ts *ThreadState, module, arg Value) Value {
	domain, ok := locale_string_or_none(ts, "textdomain", "argument", arg)
	if !ok {
		return NULL
	}
	return PyUnicode_DecodeLocale(ts, libc_libintl_of(ts).textdomain(domain), cstring{})
}

func _locale_bindtextdomain(ts *ThreadState, module Value, args []Value) Value {
	if !_PyArg_CheckPositional(ts, "bindtextdomain", len(args), 2, 2) {
		return NULL
	}
	domain, ok := locale_string_arg(ts, "bindtextdomain", "argument 1", args[0])
	if !ok {
		return NULL
	}
	if domain == "" {
		PyErr_SetString(ts, asType(get_locale_state(ts, module).Error),
			"domain must be a non-empty string")
		return NULL
	}
	var dirname *string
	if !Is(args[1], Py_None) {
		var dirname_bytes Value
		if PyUnicode_FSConverter(ts, args[1], &dirname_bytes) == 0 {
			return NULL
		}
		dir := PyBytes_AS_STRING(dirname_bytes)
		dirname = &dir
	}
	return PyUnicode_DecodeLocale(ts, libc_libintl_of(ts).bindtextdomain(domain, dirname), cstring{})
}

func _locale_bind_textdomain_codeset(ts *ThreadState, module Value, args []Value) Value {
	if !_PyArg_CheckPositional(ts, "bind_textdomain_codeset", len(args), 2, 2) {
		return NULL
	}
	domain, ok := locale_string_arg(ts, "bind_textdomain_codeset", "argument 1", args[0])
	if !ok {
		return NULL
	}
	codeset, ok := locale_string_or_none(ts, "bind_textdomain_codeset", "argument 2", args[1])
	if !ok {
		return NULL
	}
	if bound, ok := libc_libintl_of(ts).bind_textdomain_codeset(domain, codeset); ok {
		return PyUnicode_DecodeLocale(ts, bound, cstring{})
	}
	return Py_None
}

// locale_libintl_methods are the module's functions of libintl.
var locale_libintl_methods = []PyMethodDef{
	{MlName: "gettext", MlMeth: methO(_locale_gettext), MlFlags: METH_O,
		MlDoc: "gettext($module, msg, /)\n" +
			"--\n" +
			"\n" +
			"gettext(msg) -> string\n" +
			"\n" +
			"Return translation of msg."},
	{MlName: "dgettext", MlMeth: methFastcall(_locale_dgettext), MlFlags: METH_FASTCALL,
		MlDoc: "dgettext($module, domain, msg, /)\n" +
			"--\n" +
			"\n" +
			"dgettext(domain, msg) -> string\n" +
			"\n" +
			"Return translation of msg in domain."},
	{MlName: "dcgettext", MlMeth: methFastcall(_locale_dcgettext), MlFlags: METH_FASTCALL,
		MlDoc: "dcgettext($module, domain, msg, category, /)\n" +
			"--\n" +
			"\n" +
			"Return translation of msg in domain and category."},
	{MlName: "textdomain", MlMeth: methO(_locale_textdomain), MlFlags: METH_O,
		MlDoc: "textdomain($module, domain, /)\n" +
			"--\n" +
			"\n" +
			"Set the C library's textdmain to domain, returning the new domain."},
	{MlName: "bindtextdomain", MlMeth: methFastcall(_locale_bindtextdomain), MlFlags: METH_FASTCALL,
		MlDoc: "bindtextdomain($module, domain, dir, /)\n" +
			"--\n" +
			"\n" +
			"Bind the C library's domain to dir."},
	{MlName: "bind_textdomain_codeset", MlMeth: methFastcall(_locale_bind_textdomain_codeset), MlFlags: METH_FASTCALL,
		MlDoc: "bind_textdomain_codeset($module, domain, codeset, /)\n" +
			"--\n" +
			"\n" +
			"Bind the C library's domain to codeset."},
}

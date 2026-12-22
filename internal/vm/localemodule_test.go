//go:build darwin || linux

package vm

import (
	"encoding/binary"
	"runtime"
	"strings"
	"testing"
)

func TestLocaleModule(t *testing.T) {
	checkSameAsCPython(t, `
import _locale, locale
print(sorted(n for n in dir(_locale) if n != "__file__"), _locale.__doc__)
for n in dir(_locale):
    v = getattr(_locale, n)
    if n[0].isupper():
        print(n, v, getattr(v, "__mro__", None))
    elif callable(v) and not n.startswith("__"):
        print(n, v.__doc__, v.__text_signature__)

def f(g, *a):
    try:
        return g(*a)
    except Exception as e:
        return type(e), str(e)

s = _locale.setlocale
for a in ((), (0, "C", 1), ("x",), (0, 1), (0, b"C"), (0, "\0"), (0, "C\0"), (1.5,), (2**31,), (-1,), (-1, "C"),
          (99,), (99, "C"), (0, "\udc80"), (0, "xx_YY.UTF-8"), (0, "."), (0, ".."), (0, "a/b"), (0, "x" * 300)):
    print(a, f(s, *a))
for a in ((), ("a",), ("a", 1), (b"a", "a"), ("a\0", "a"), ("a", "a\0b"), ("a", "a", "a")):
    print(a, f(_locale.strcoll, *a))
for a in ("a\0", 1, b"a", "", "\ud800", "\U0010ffff"):
    print(ascii(a), ascii(f(_locale.strxfrm, a)))
for a in ("a", None, -1, 10**6, 2**40):
    print(repr(a), f(_locale.nl_langinfo, a))
`)
}

// localeCases prints everything that depends on the locale in the locales
// of argv.
const localeCases = `
import _locale, datetime, decimal, locale, re, time
def f(g, *a):
    try:
        return g(*a)
    except Exception as e:
        return type(e), str(e)

items = sorted((n, getattr(_locale, n)) for n in dir(_locale) if n[0].isupper() and
               not n.startswith("LC_") and n not in ("Error", "CHAR_MAX"))
cats = [locale.LC_ALL, locale.LC_CTYPE, locale.LC_COLLATE, locale.LC_MONETARY, locale.LC_NUMERIC,
        locale.LC_TIME, locale.LC_MESSAGES]
words = ["a", "B", "\xe9", "z", "\xc4", "\u3042", "\u4e00", "10", "9", "", "\ufb00", "\U0001f600"]
times = (2026, 2, 3, 14, 5, 6, 1, 34, 0), (2026, 10, 21, 2, 5, 6, 2, 294, 0)
for name in names:
    for cat in cats:
        print(name, cat, f(locale.setlocale, cat, name), locale.setlocale(locale.LC_ALL))
    print(f(_locale.localeconv))
    print([(n, f(_locale.nl_langinfo, v)) for n, v in items])
    print(locale.getencoding(), f(locale.getlocale), f(locale.getlocale, locale.LC_TIME))
    for x in 123456789, -1234, 1234567.891, 1e100, 1234567.5 + 2j, decimal.Decimal("1234567.891"):
        print(x, f(format, x, "n"), f(format, x, "030n"), f(format, x, ".3n"), f(format, x, ","))
    print(f(locale.format_string, "%.2f", 1234567.891, True), f(locale.currency, 1234.5, True, True),
          f(locale.atof, "1.234,5"), f(locale.str, 3.14))
    for x in times:
        print([f(time.strftime, q, x) for q in ("%A %a", "%B %b %Ob %OB", "%c", "%x", "%X", "%p", "%r", "\xe9%d")])
    d = datetime.datetime(2026, 12, 22, 15, 4, 5)
    print(f(d.strftime, "%A %d %B %Y"), f(lambda: datetime.datetime.strptime(d.strftime("%c"), "%c")))
    if collation:
        print([order(f(_locale.strcoll, a, b)) for a in words for b in words])
        print([ascii(f(_locale.strxfrm, a)) for a in words])
    word = re.compile(rb"\w", re.L)
    print([i for i in range(256) if word.match(bytes([i]))])
    print([[j for j in range(256) if re.match(re.escape(bytes([i])), bytes([j]), re.L | re.I)]
           for i in range(128, 256, 5)])
`

func TestLocales(t *testing.T) {
	// strcoll(3) of linux documents the sign of the result only.
	head := `names = ["C", "POSIX", "C.UTF-8"]; collation = True; order = lambda n: (n > 0) - (n < 0)`
	if runtime.GOOS == "darwin" {
		// The machine's other locales: two that group digits in another
		// way than by three, encodings of each kind.
		head = `names = ["", "C", "POSIX", "C.UTF-8", "en_US.UTF-8", "fr_FR.UTF-8", "fr_FR", "de_DE.ISO8859-1",
    "hi_IN.UTF-8", "ar_SA.UTF-8", "ru_RU.KOI8-R", "ja_JP.UTF-8", "ja_JP.eucJP", "ja_JP.SJIS", "zh_TW.Big5",
    "cs_CZ.ISO8859-2", "UTF-8", "sv_SE.UTF-8", "C/fr_FR.UTF-8/C/de_DE.UTF-8", "fr_FR.UTF-8/C", "//", "C//en_US",
    "C/C/C/C/C/C/C", "it_IT.UTF-8/"]; collation = True; order = lambda n: n`
	}
	checkSameAsCPython(t, head+localeCases)
}

func TestLocaleMixedCategories(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("needs the locales of macOS")
	}
	// Strings of a category whose encoding is not LC_CTYPE's.
	checkSameAsCPython(t, `
import _locale, decimal, locale, time
for ctype in "C", "fr_FR.ISO8859-1", "ja_JP.eucJP", "en_US.UTF-8":
    for other in "fr_FR.UTF-8", "fr_FR.ISO8859-15", "ja_JP.eucJP", "ru_RU.CP866":
        locale.setlocale(locale.LC_ALL, other)
        locale.setlocale(locale.LC_CTYPE, ctype)
        print(ctype, other, locale.setlocale(locale.LC_ALL))
        for g in (_locale.localeconv, lambda: _locale.nl_langinfo(_locale.MON_2), lambda: _locale.nl_langinfo(_locale.CRNCYSTR),
                  lambda: format(1234567.5, "n"), lambda: format(decimal.Decimal("1234567.5"), "n"),
                  lambda: time.strftime("%B %a", (2026, 2, 3, 14, 5, 6, 1, 34, 0)), lambda: locale.getencoding(),
                  lambda: open(__import__("os").devnull).encoding):
            try:
                print(ascii(g()))
            except Exception as e:
                print(type(e), ascii(str(e)))
`)
}

// TestLocaleOfRun checks that the interpreters of a run share the locale,
// and that another run has its own.
func TestLocaleOfRun(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("needs the locales of macOS")
	}
	checkSameAsCPython(t, `
import _interpreters, locale, threading
locale.setlocale(locale.LC_ALL, "de_DE.UTF-8")
t = threading.Thread(target=lambda: print(f"{1234567:n}")); t.start(); t.join()
i = _interpreters.create()
_interpreters.run_string(i, "import locale; print(f'{1234567:n}'); locale.setlocale(locale.LC_NUMERIC, 'en_US.UTF-8')")
print(f"{1234567:n}", locale.setlocale(locale.LC_NUMERIC))
_interpreters.destroy(i)
`)
	a, b := newInitializedThreadState(t), newInitializedThreadState(t)
	name := "de_DE.UTF-8"
	if _, ok := libc_setlocale(a, LC_ALL, &name); !ok {
		t.Fatal("setlocale failed")
	}
	if got, _ := libc_setlocale(a, LC_NUMERIC, nil); got != name {
		t.Errorf("the run's locale is %s", got)
	}
	if got, _ := libc_setlocale(b, LC_NUMERIC, nil); got != "C" {
		t.Errorf("the other run's locale is %s", got)
	}
}

func TestLocaleMessageCatalog(t *testing.T) {
	// A catalog of three messages, as Tools/i18n/msgfmt.py makes them.
	ids := []string{"", "Hello", "one\x00many"}
	strs := []string{"Content-Type: text/plain; charset=UTF-8\nX: y\n", "Hall\u00e5", "en\x00flera"}
	for _, order := range []binary.AppendByteOrder{binary.LittleEndian, binary.BigEndian} {
		n := len(ids)
		data := order.AppendUint32(nil, 0x950412de)
		for _, v := range []int{0, n, 28, 28 + 8*n, 0, 28 + 16*n} {
			data = order.AppendUint32(data, uint32(v))
		}
		off := 28 + 16*n
		body := ""
		for _, s := range append(append([]string{}, ids...), strs...) {
			data = order.AppendUint32(data, uint32(len(s)))
			data = order.AppendUint32(data, uint32(off+len(body)))
			body += s + "\x00"
		}
		data = append(data, body...)
		c := libc_parse_catalog(data)
		if c == nil || c.charset != "UTF-8" || c.messages["Hello"] != "Hall\u00e5" || c.messages["one"] != "en" {
			t.Errorf("%v", c)
		}
		for i := range data {
			libc_parse_catalog(data[:i]) // cut data must not panic
		}
	}
	// As gettext._expand_lang("sv_SE.UTF-8@x"), without the codeset that
	// locale.normalize() adds.
	names := strings.Join(libc_expand_lang("sv_SE.UTF-8@x"), " ")
	if want := "sv_SE.UTF-8@x sv_SE@x sv.UTF-8@x sv@x sv_SE.UTF-8 sv_SE sv.UTF-8 sv"; names != want {
		t.Errorf("%s, want %s", names, want)
	}
}

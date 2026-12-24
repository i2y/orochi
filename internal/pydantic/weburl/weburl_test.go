package weburl

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

// The tests of url 2.5.8 (tests/wpt.rs, tests/unit.rs) with its data files, which are those of web-platform-tests. Left out: setters that this
// package does not have, origins, file paths.

func mustParse(t *testing.T, s string) *URL {
	t.Helper()
	u, err := Parse(s)
	if err != nil {
		t.Fatalf("%q: %v", s, err)
	}
	return u
}

// rustEscape is str::escape_default, which the names in expected_failures.txt went through.
func rustEscape(s string) string {
	var b strings.Builder
	for _, c := range s {
		switch {
		case c == '\t':
			b.WriteString(`\t`)
		case c == '\n':
			b.WriteString(`\n`)
		case c == '\r':
			b.WriteString(`\r`)
		case c == '\'' || c == '"' || c == '\\':
			b.WriteByte('\\')
			b.WriteRune(c)
		case ' ' <= c && c <= '~':
			b.WriteRune(c)
		default:
			fmt.Fprintf(&b, `\u{%x}`, c)
		}
	}
	return b.String()
}

// components returns the attributes that the URL class of JavaScript has (src/quirks.rs).
func components(u *URL) map[string]string {
	trim := func(s string) string {
		if len(s) == 1 {
			return ""
		}
		return s
	}
	m := map[string]string{"href": u.String(), "protocol": u.Scheme() + ":", "username": u.Username(), "pathname": u.Path()}
	m["password"], _ = u.Password()
	m["hostname"], _ = u.Host()
	m["host"] = u.serialization[u.hostStart:u.hostEnd]
	m["port"] = ""
	if port, ok := u.Port(); ok {
		m["port"] = fmt.Sprint(port)
		m["host"] += ":" + m["port"]
	}
	m["search"], m["hash"] = "", ""
	if q, ok := u.Query(); ok {
		m["search"] = trim("?" + q)
	}
	if f, ok := u.Fragment(); ok {
		m["hash"] = trim("#" + f)
	}
	return m
}

func setPathname(u *URL, path string) {
	switch special := u.IsSpecial(); {
	case u.CannotBeABase():
	case strings.HasPrefix(path, "/") || special && strings.HasPrefix(path, "\\"):
		u.SetPath(path)
	case special || path != "" || !u.HasHost():
		u.SetPath("/" + path)
	default:
		u.SetPath(path)
	}
}

func setPortText(u *URL, text string) {
	if !u.HasHost() || u.Scheme() == "file" {
		return
	}
	if port, ok, _, err := parsePort(urlInput{text}, u.Scheme(), inSetter); err == 0 {
		u.setPort(port, ok)
	}
}

func setHostname(u *URL, host string) {
	if u.CannotBeABase() {
		return
	}
	st := schemeTypeOf(u.Scheme())
	if st == fileScheme && host == "" {
		u.setHost(parsedHost{})
		return
	}
	if st == fileScheme {
		return // the original has a parser of its own for it, which this package does not need
	}
	h, rest, err := (&parser{}).parseURLHost(urlInput{host}, st)
	if err != 0 || rest.startsWith(':') {
		return
	}
	if password, _ := u.Password(); h.text == "" && (st == specialNotFile || u.hasPort || u.Username() != "" || password != "") {
		return
	}
	u.setHost(h)
}

func TestWebPlatformTests(t *testing.T) {
	data, err := os.ReadFile("testdata/expected_failures.txt")
	if err != nil {
		t.Fatal(err)
	}
	expected := map[string]bool{}
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		expected[line] = true
	}
	count := 0
	report := func(name, problem string) {
		count++
		if expected[name] != (problem != "") {
			t.Errorf("%s: %q, expected failure: %v", name, problem, expected[name])
		}
		delete(expected, name)
	}
	compare := func(u *URL, want map[string]any) string {
		for name, value := range components(u) {
			if s, ok := want[name].(string); ok && s != value {
				return fmt.Sprintf("%s is %q, not %q", name, value, s)
			}
		}
		return ""
	}

	var tests []json.RawMessage
	readJSON(t, "urltestdata.json", &tests)
	for _, raw := range tests {
		var test map[string]any
		if json.Unmarshal(raw, &test) != nil {
			continue // a comment
		}
		input := test["input"].(string)
		name := "<" + rustEscape(input) + ">"
		var base *URL
		if s, ok := test["base"].(string); ok {
			name += " against <" + rustEscape(s) + ">"
			if base, err = Parse(s); err != nil {
				report(name, "base: "+err.Error())
				continue
			}
		}
		u, err := ParseWith(input, base, nil)
		switch {
		case test["failure"] == true:
			if err == nil {
				report(name, "no failure")
			} else {
				report(name, "")
			}
		case err != nil:
			report(name, err.Error())
		default:
			report(name, compare(u, test))
		}
	}

	var setters map[string]json.RawMessage
	readJSON(t, "setters_tests.json", &setters)
	set := map[string]func(*URL, string){"pathname": setPathname, "port": setPortText, "hostname": setHostname}
	for kind, raw := range setters {
		if set[kind] == nil {
			for name := range expected {
				if strings.Contains(name, " set "+kind+" to ") {
					delete(expected, name)
				}
			}
			continue
		}
		var tests []struct {
			Href     string
			NewValue string `json:"new_value"`
			Expected map[string]any
		}
		if err := json.Unmarshal(raw, &tests); err != nil {
			t.Fatal(err)
		}
		for _, test := range tests {
			name := fmt.Sprintf("<%s> set %s to <%s>", rustEscape(test.Href), kind, rustEscape(test.NewValue))
			u, err := Parse(test.Href)
			if err != nil {
				report(name, err.Error())
				continue
			}
			if kind == "hostname" && u.Scheme() == "file" && test.NewValue != "" {
				continue
			}
			set[kind](u, test.NewValue)
			report(name, compare(u, test.Expected))
		}
	}
	for name := range expected {
		t.Errorf("%s: expected to fail, but did not run", name)
	}
	if count < 900 {
		t.Errorf("only %d tests", count)
	}
	t.Logf("%d tests", count)
}

func TestURLUnits(t *testing.T) {
	same := func(got, want any) {
		t.Helper()
		if got != want {
			t.Errorf("%v, not %v", got, want)
		}
	}
	join := func(base *URL, input string) *URL {
		t.Helper()
		u, err := ParseWith(input, base, nil)
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	base := mustParse(t, "sc://%C3%B1")
	same(join(base, "/resources/testharness.js").String(), "sc://%C3%B1/resources/testharness.js")
	same(join(base, "").String(), "sc://%C3%B1")

	for input, want := range map[string]string{
		"http://www.mozilla.org": "www.mozilla.org", "http://1.35.33.49": "1.35.33.49", "http://0x1.0X23.0x21.061": "1.35.33.49",
		"http://0x1232131": "1.35.33.49", "http://111": "0.0.0.111", "http://[::]": "[::]", "http://[::1]": "[::1]",
		"http://[2001:0db8:85a3:08d3:1319:8a2e:0370:7344]": "[2001:db8:85a3:8d3:1319:8a2e:370:7344]",
		"http://[0::2]":        "[::2]",
		"http://[0::ffff:0:2]": "[::ffff:0:2]", "http://☃.net/": "xn--n3h.net", "file://./foo": ".", "http://.org": ".org",
	} {
		host, _ := mustParse(t, input).Host()
		same(host, want)
	}
	for input, want := range map[string]HostKind{"http://111": HostIPv4, "http://[::]": HostIPv6, "http://a": HostDomain, "mailto:test@example.net": HostNone} {
		same(mustParse(t, input).HostKind(), want)
	}
	for _, input := range []string{"http://1.35.+33.49", "http://2..2.3", "http://42.0x1232131", "http://192.168.0.257"} {
		if u, err := Parse(input); err == nil {
			t.Errorf("%q gives %q", input, u)
		}
	}
	mustParse(t, "http://goșu.ro")
	mustParse(t, "https://r2---sn-huoa-cvhl.googlevideo.com/crossdomain.xml")

	for input, want := range map[string]string{
		"http://example.com/": "http://example.com/", "http://addslash.com": "http://addslash.com/", "http://@emptyuser.com/": "http://emptyuser.com/",
		"http://:@emptypass.com/": "http://emptypass.com/", "http://user@user.com/": "http://user@user.com/",
		"http://user:pass@userpass.com/": "http://user:pass@userpass.com/", "http://slashquery.com/path/?q=something": "http://slashquery.com/path/?q=something",
		"http://noslashquery.com/path?q=something": "http://noslashquery.com/path?q=something", "https://example.com:443/": "https://example.com/",
	} {
		same(mustParse(t, input).String(), want)
	}

	u := mustParse(t, "https://example.net/hello")
	same(u.SetHost("foo.com"), nil)
	same(u.String(), "https://foo.com/hello")
	same(u.SetHost(""), error(EmptyHost))
	same(u.String(), "https://foo.com/hello")
	u = mustParse(t, "foo://ș")
	same(u.String(), "foo://%C8%99")
	same(u.SetHost("goșu.ro"), nil)
	same(u.String(), "foo://go%C8%99u.ro")
	u = mustParse(t, "moz:/baz")
	same(u.SetHost("servo"), nil)
	same(u.String(), "moz://servo/baz")
	u = mustParse(t, "file://server/share/foo/bar")
	same(u.SetHost("foo"), nil)
	same(u.String(), "file://foo/share/foo/bar")
	same(mustParse(t, "mailto:a").SetHost("b"), error(SetHostOnCannotBeABaseUrl))

	u = mustParse(t, "postgres://postgres@localhost/")
	for _, step := range [][3]string{
		{"diesel_foo", "/diesel_foo", "postgres://postgres@localhost/diesel_foo"}, {"", "", "postgres://postgres@localhost"},
		{"foo", "/foo", "postgres://postgres@localhost/foo"}, {"/bar", "/bar", "postgres://postgres@localhost/bar"},
		{"/", "/", "postgres://postgres@localhost/"}, {"/foo", "/foo", "postgres://postgres@localhost/foo"},
	} {
		u.SetPath(step[0])
		same(u.Path(), step[1])
		same(u.String(), step[2])
	}
	mustParse(t, "file://").SetPath("x")
	u = mustParse(t, "http://example.com:8000")
	setPortText(u, "\x009000")
	port, _ := u.Port()
	same(port, uint16(8000))

	for _, input := range []string{"m:/.//\\", "l://\x01:"} {
		s := mustParse(t, input).String()
		same(mustParse(t, s).String(), s)
	}

	u = mustParse(t, "fIlE:p:?../")
	same(u.String(), "file:///p:?../")
	same(u.Path(), "/p:")
	for input, want := range map[string]string{"a": "file:///p:/a", "": "file:///p:?../", "?x": "file:///p:?x", ".": "file:///p:/", "..": "file:///p:/",
		"../": "file:///p:/"} {
		same(join(u, input).String(), want)
	}
	u = mustParse(t, "fIlE:p:/x|?../")
	same(u.String(), "file:///p:/x|?../")
	same(u.Path(), "/p:/x|")
	same(join(u, "a").String(), "file:///p:/a")

	pairs := func(s string) (list []string) {
		q, _ := mustParse(t, s).Query()
		for {
			name, value, rest, ok := NextQueryPair(q)
			if !ok {
				return list
			}
			list = append(list, name+"="+value)
			q = rest
		}
	}
	for input, want := range map[string][]string{
		"https://example.com/products?page=2#fragment": {"page=2"}, "https://example.com/products": nil, "https://example.com/?country=español": {"country=español"},
		"https://example.com/products?page=2&sort=desc": {"page=2", "sort=desc"},
		"http://a/?&&a+b=%C3%B1+%zz&c&=d&%ff%e3%81=e=f": {"a b=ñ %zz", "c=", "=d", "\uFFFD\uFFFD=e=f"},
	} {
		if got := pairs(input); !slices.Equal(got, want) {
			t.Errorf("%q: %q, not %q", input, got, want)
		}
	}
}

func TestSyntaxViolations(t *testing.T) {
	last := func(input string, base *URL) (list []SyntaxViolation) {
		if _, err := ParseWith(input, base, func(v SyntaxViolation) { list = append(list, v) }); err != nil {
			t.Fatal(err)
		}
		return list
	}
	for _, test := range []struct {
		input, text string
		v           SyntaxViolation
	}{
		{"http:////mozilla.org:42", "expected //", ExpectedDoubleSlash},
		{"http://mozilla.org\\path", "backslash", Backslash},
		{"http://mozilla.org/\\foo", "backslash", Backslash},
		{" http://mozilla.org", "leading or trailing control or space character are ignored in URLs", C0SpaceIgnored},
		{"http://user:pass@mozilla.org", "embedding authentication information (username or password) in an URL is not recommended", EmbeddedCredentials},
		{"http:///mozilla.org", "expected //", ExpectedDoubleSlash},
		{"file:/foo.txt", "expected // after file:", ExpectedFileDoubleSlash},
		{"file://mozilla.org/c:/file.txt", "file: with host and Windows drive letter", FileWithHostAndWindowsDrive},
		{"http://mozilla.org/^", "non-URL code point", NonUrlCodePoint},
		{"http://mozilla.org/#\x000", "NULL characters are ignored in URL fragment identifiers", NullInFragment},
		{"http://mozilla.org/%1", "expected 2 hex digits after %", PercentDecode},
		{"http://mozilla.org\t/foo", "tabs or newlines are ignored in URLs", TabOrNewlineIgnored},
		{"http://user@:pass@mozilla.org", "unencoded @ sign in username or password", UnencodedAtSign},
	} {
		got := last(test.input, nil)
		if len(got) == 0 || got[len(got)-1] != test.v || test.v.String() != test.text {
			t.Errorf("%q: %v, not %v", test.input, got, test.text)
		}
	}
	got := append(last("http:////mozilla.org", nil), last("/sub\\path", mustParse(t, "http://mozilla.org"))...)
	if !slices.Equal(got, []SyntaxViolation{ExpectedDoubleSlash, Backslash}) {
		t.Errorf("%v", got)
	}
}

// growth returns how many times as long large takes as small, at best. When that
// is more than most, it measures again, for a minute: a machine that does
// something else in between makes some of the times longer, but not all.
func growth(most float64, small, large func()) float64 {
	took := func(f func()) time.Duration {
		start := time.Now()
		f()
		return time.Since(start)
	}
	best := math.Inf(1)
	for end := time.Now().Add(time.Minute); ; {
		// The shorter of two: one that is stopped would hide the growth.
		one := took(small)
		best = min(best, float64(took(large))/float64(max(min(one, took(small)), 100*time.Microsecond)))
		if best <= most || time.Now().After(end) {
			return best
		}
	}
}

// TestLinearTime parses texts of a megabyte that are bad for a parser which looks
// at something again and again: they take about 16 times as long as a sixteenth
// of them.
func TestLinearTime(t *testing.T) {
	r := strings.Repeat
	for name, text := range map[string]func(n int) string{
		"dots":          func(n int) string { return "x://" + r("a", n/2) + r("/..", n/6) },
		"special dots":  func(n int) string { return "http://a" + r("/..", n/3) },
		"escaped dots":  func(n int) string { return "http://a/" + r("b/%2E%2e/", n/9) },
		"file dots":     func(n int) string { return "file:///C:" + r("/..", n/3) },
		"file slashes":  func(n int) string { return "file:" + r("/", n) },
		"slashes":       func(n int) string { return "http:" + r("/", n) + "a" },
		"at signs":      func(n int) string { return "http://" + r("@", n) + "a" },
		"userinfo":      func(n int) string { return "http://" + r("a:", n/2) + "@a" },
		"tabs":          func(n int) string { return "http:/" + r("\t", n) + "/a" },
		"percent":       func(n int) string { return "http://a/" + r("%\t", n/2) },
		"labels":        func(n int) string { return "http://" + r("a.", n/2) },
		"wide labels":   func(n int) string { return "http://" + r("ü.", n/3) },
		"wide dots":     func(n int) string { return "http://" + r("ü。", n/5) },
		"wide label":    func(n int) string { return "http://" + r("ü", n/2) },
		"marks":         func(n int) string { return "http://a" + r("\u0316\u0300", n/4) },
		"ignored":       func(n int) string { return "http://a" + r("\u00AD", n/2) },
		"joiners":       func(n int) string { return "http://" + r("\u200C", n/3) },
		"numbers":       func(n int) string { return "http://" + r("1.", n/2) },
		"long number":   func(n int) string { return "http://0x" + r("0", n) },
		"colons":        func(n int) string { return "http://[" + r(":", n) + "]" },
		"brackets":      func(n int) string { return "x://" + r("[", n) },
		"punycode":      func(n int) string { return "http://xn--" + r("a", n) },
		"punycode list": func(n int) string { return "http://" + r("xn--4can8av2009b.", n/17) },
		"long punycode": func(n int) string { return "http://" + r("xn--"+r("a", 1996)+".", n/2001) },
		"long labels":   func(n int) string { return "http://" + r(r("ü", 1000)+".", n/2001) },
		"queries":       func(n int) string { return "http://a?" + r("?", n) + "#" + r("#", n) },
		"opaque":        func(n int) string { return "x:" + r(" ", n) + "?" },
	} {
		parse := func(n int) func() {
			s := text(n)
			return func() { _, _ = ParseWith(s, nil, func(SyntaxViolation) {}) }
		}
		times := growth(64, parse(1<<16), parse(1<<20))
		if times > 64 {
			t.Errorf("%s: 1 MB takes %.0f times as long as 64 KB", name, times)
		} else if testing.Verbose() {
			t.Logf("%-14s %.1f", name, times)
		}
	}
}

func BenchmarkParse(b *testing.B) {
	for _, s := range []string{"https://example.com/", "https://user:pw@example.com:8080/a/b/../c?x=1&y=2#frag", "https://münchen.example/straße?q=ü"} {
		b.Run(s, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if _, err := Parse(s); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

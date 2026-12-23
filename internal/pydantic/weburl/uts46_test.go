package weburl

import (
	"bufio"
	"compress/gzip"
	"encoding/json"
	"os"
	"strconv"
	"strings"
	"testing"
)

// The tests of idna 1.1.0 (tests/punycode.rs, tests/unitbis.rs, tests/uts46.rs) with its data files.

func readJSON(t *testing.T, name string, to any) {
	t.Helper()
	data, err := os.ReadFile("testdata/" + name)
	if err == nil {
		err = json.Unmarshal(data, to)
	}
	if err != nil {
		t.Fatal(err)
	}
}

func TestPunycode(t *testing.T) {
	var tests, bad []struct{ Description, Decoded, Encoded string }
	readJSON(t, "punycode_tests.json", &tests)
	readJSON(t, "bad_punycode_tests.json", &bad)
	if len(tests) == 0 || len(bad) == 0 {
		t.Fatal("no tests")
	}
	for _, test := range tests {
		if got, ok := DecodePunycode(test.Encoded); !ok || got != test.Decoded {
			t.Errorf("%s: decoding %q gives %q, %v, not %q", test.Description, test.Encoded, got, ok, test.Decoded)
		}
		if got, ok := appendPunycode(nil, []rune(test.Decoded)); !ok || string(got) != test.Encoded {
			t.Errorf("%s: encoding %q gives %q, %v, not %q", test.Description, test.Decoded, got, ok, test.Encoded)
		}
	}
	for _, test := range bad {
		if _, ok := appendPunycode(nil, []rune(test.Decoded)); ok {
			t.Errorf("%s: no overflow", test.Description)
		}
	}
}

func TestIDNAUnits(t *testing.T) {
	strict := func(s string) (string, bool) { return toASCII(s, &denySTD3, hyphensCheck, dnsLengthVerify) }
	for _, s := range []string{"xn--", "xn---", "xn-----", "xn--.", "xn--...", ".xn--", "...xn--", "xn--.xn--", "xn--.example.org"} {
		if got, ok := strict(s); ok {
			t.Errorf("strict %q gives %q", s, got)
		}
		if got, ok := DomainToASCII(s); ok {
			t.Errorf("%q gives %q", s, got)
		}
	}
	for _, s := range []string{"\U00011C3A", "\u850f.\U00011C3A", "\u850f\uff61\U00011C3A", "0a.\u05D0", "0à.\u05D0", "xn--0ca24w", "xn--f\u034a-PTP",
		"xn--55555577"} {
		if got, ok := strict(s); ok {
			t.Errorf("strict %q gives %q", s, got)
		}
	}
	for s, want := range map[string]string{"abc": "abc", "123": "123", "אבּג": "xn--kdb3bdf", "ابج": "xn--mgbcm", "abc.ابج": "abc.xn--mgbcm",
		"אבּג.ابج": "xn--kdb3bdf.xn--mgbcm", "☕.com": "xn--53h.com"} {
		if got, ok := strict(s); !ok || got != want {
			t.Errorf("strict %q gives %q, %v, not %q", s, got, ok, want)
		}
	}
	for s, want := range map[string]string{"Bloß.de": "bloß.de", "xn--blo-7ka.de": "bloß.de", "u\u0308.com": "ü.com", "xn--tda.com": "ü.com",
		"xn--u-ccb.com": "", "a⒈com": "", "xn--a-ecp.ru": "", "xn--0.pt": "", "日本語。ＪＰ": "日本語.jp", "☕.us": "☕.us"} {
		if got, ok := DomainToUnicode(s); ok != (want != "") || ok && got != want {
			t.Errorf("ToUnicode of %q gives %q, %v, not %q", s, got, ok, want)
		}
	}
	if got, ok := toUnicode("xn--A-1ga", &denySTD3, hyphensCheck); !ok || got != "aö" {
		t.Errorf("ToUnicode of xn--A-1ga gives %q, %v", got, ok)
	}
}

// changedInUnicode16: IdnaTestV2.txt is that of Unicode 16, and pydantic-core 2.50.5 is built with the data of 15.1, where these characters are
// disallowed (from 16 on they are mapped or ignored).
func changedInUnicode16(c rune) bool {
	switch c {
	case 0x4C0, 0x115F, 0x1160, 0x2132, 0x2183, 0x3164, 0xFFA0:
		return true
	}
	return 0x10A0 <= c && c <= 0x10C5
}

func TestIdnaTestV2(t *testing.T) {
	f, err := os.Open("testdata/IdnaTestV2.txt.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	unescape := func(s string) string {
		var b strings.Builder
		for {
			i := strings.IndexByte(s, '\\')
			if i < 0 {
				b.WriteString(s)
				return b.String()
			}
			b.WriteString(s[:i])
			if s[i+1] == '\\' {
				b.WriteByte('\\')
				s = s[i+2:]
				continue
			}
			c, err := strconv.ParseUint(s[i+2:i+6], 16, 16)
			if err != nil {
				t.Fatal(err)
			}
			if 0xD800 <= c && c < 0xE000 {
				b.WriteString(s[i : i+6]) // as the original does
			} else {
				b.WriteRune(rune(c))
			}
			s = s[i+6:]
		}
	}
	hasStatus := func(s string) bool { return s != "" && s != "[]" }
	scanner := bufio.NewScanner(z)
	count, changed := 0, 0
	for n := 1; scanner.Scan(); n++ {
		line, _, _ := strings.Cut(scanner.Text(), "#")
		if line == "" {
			continue
		}
		fields := strings.Split(line, ";")
		for i := range fields {
			fields[i] = strings.TrimSpace(fields[i])
		}
		source, unicode, unicodeStatus := unescape(fields[0]), unescape(fields[1]), fields[2]
		if unicode == "" {
			unicode = source
		}
		ascii, asciiStatus := fields[3], fields[4]
		if ascii == "" {
			ascii = unicode
		}
		if asciiStatus == "" {
			asciiStatus = unicodeStatus
		}
		younger := strings.ContainsFunc(source, changedInUnicode16)
		if younger {
			changed++
			asciiStatus, unicodeStatus = "[P1]", "[P1]"
		}
		check := func(what, got string, ok bool, want, status string) {
			if hasStatus(status) {
				if ok && !(what == "ToUnicode" && strings.Contains(status, "X4_2")) {
					t.Errorf("line %d: %s of %q gives %q, not the error %s", n, what, source, got, status)
				}
			} else if !ok || got != want {
				t.Errorf("line %d: %s of %q gives %q, %v, not %q", n, what, source, got, ok, want)
			}
		}
		u, ok := toUnicode(source, &denySTD3, hyphensCheck)
		check("ToUnicode", u, ok, unicode, unicodeStatus)
		a, ok := toASCII(source, &denySTD3, hyphensCheck, dnsLengthVerify)
		check("ToASCII", a, ok, ascii, asciiStatus)

		// both at once
		var sink, asciiSink []byte
		result := process(source, &denySTD3, hyphensCheck, false, func([]rune, []rune, bool) bool { return true }, &sink, &asciiSink)
		u, a, ok = string(sink), string(asciiSink), result != processValidityError
		if result == processPassthrough {
			u = source
		}
		if a == "" {
			a = u
		}
		check("ToUnicode", u, ok, unicode, unicodeStatus)
		check("ToASCII", a, ok && verifyDNSLength(a, false), ascii, asciiStatus)
		count++
	}
	if err := scanner.Err(); err != nil || count < 6000 || changed == 0 {
		t.Errorf("%d tests, %d with changed characters, %v", count, changed, err)
	}
}

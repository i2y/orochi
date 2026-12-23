package weburl

import (
	"math"
	"strconv"
	"strings"
	"unicode/utf8"
)

// This file is a translation of url 2.5.8, src/parser.rs (rust-url, MIT OR Apache-2.0).

// ParseError is the reason why a text is no URL. The zero value is no error.
type ParseError uint8

const (
	EmptyHost ParseError = iota + 1
	IdnaError
	InvalidPort
	InvalidIpv4Address
	InvalidIpv6Address
	InvalidDomainCharacter
	RelativeUrlWithoutBase
	RelativeUrlWithCannotBeABaseBase
	SetHostOnCannotBeABaseUrl
	Overflow
	// OutOfMemory is an error of ParseWithin only: its function fits said no.
	OutOfMemory
)

var parseErrorTexts = [...]string{
	EmptyHost:                        "empty host",
	IdnaError:                        "invalid international domain name",
	InvalidPort:                      "invalid port number",
	InvalidIpv4Address:               "invalid IPv4 address",
	InvalidIpv6Address:               "invalid IPv6 address",
	InvalidDomainCharacter:           "invalid domain character",
	RelativeUrlWithoutBase:           "relative URL without a base",
	RelativeUrlWithCannotBeABaseBase: "relative URL with a cannot-be-a-base base",
	SetHostOnCannotBeABaseUrl:        "a cannot-be-a-base URL doesn’t have a host to set",
	Overflow:                         "URLs more than 4 GB are not supported",
	OutOfMemory:                      "out of memory",
}

func (e ParseError) Error() string { return parseErrorTexts[e] }

// SyntaxViolation is a deviation from the syntax that does not keep a text from being a URL.
type SyntaxViolation uint8

const (
	Backslash SyntaxViolation = iota + 1
	C0SpaceIgnored
	EmbeddedCredentials
	ExpectedDoubleSlash
	ExpectedFileDoubleSlash
	FileWithHostAndWindowsDrive
	NonUrlCodePoint
	NullInFragment
	PercentDecode
	TabOrNewlineIgnored
	UnencodedAtSign
)

var syntaxViolationTexts = [...]string{
	0:                           "",
	Backslash:                   "backslash",
	C0SpaceIgnored:              "leading or trailing control or space character are ignored in URLs",
	EmbeddedCredentials:         "embedding authentication information (username or password) in an URL is not recommended",
	ExpectedDoubleSlash:         "expected //",
	ExpectedFileDoubleSlash:     "expected // after file:",
	FileWithHostAndWindowsDrive: "file: with host and Windows drive letter",
	NonUrlCodePoint:             "non-URL code point",
	NullInFragment:              "NULL characters are ignored in URL fragment identifiers",
	PercentDecode:               "expected 2 hex digits after %",
	TabOrNewlineIgnored:         "tabs or newlines are ignored in URLs",
	UnencodedAtSign:             "unencoded @ sign in username or password",
}

func (v SyntaxViolation) String() string { return syntaxViolationTexts[v] }

// The percent-encode sets of the standard.
var (
	fragmentSet     = controlsSet.add(" \"<>`")
	pathSet         = fragmentSet.add("#?{}")
	userinfoSet     = pathSet.add("/:;=@[\\]^|")
	querySet        = controlsSet.add(" \"#<>")
	specialQuerySet = querySet.add("'")
)

type schemeType uint8

const (
	notSpecial schemeType = iota
	specialNotFile
	fileScheme
)

func schemeTypeOf(scheme string) schemeType {
	switch scheme {
	case "http", "https", "ws", "wss", "ftp":
		return specialNotFile
	case "file":
		return fileScheme
	}
	return notSpecial
}

// IsSpecialScheme: scheme is http, https, ws, wss, ftp or file.
func IsSpecialScheme(scheme string) bool { return schemeTypeOf(scheme) != notSpecial }

func defaultPort(scheme string) (uint16, bool) {
	switch scheme {
	case "http", "ws":
		return 80, true
	case "https", "wss":
		return 443, true
	case "ftp":
		return 21, true
	}
	return 0, false
}

func isTabOrNewline(c byte) bool { return c == '\t' || c == '\n' || c == '\r' }

func isASCIIAlpha(c byte) bool { return 'a' <= c|0x20 && c|0x20 <= 'z' }

// urlInput is the rest of the input. next skips tabs and newlines.
type urlInput struct{ s string }

const noChar rune = -1

// next returns noChar at the end.
func (in *urlInput) next() rune {
	c, _ := in.nextText()
	return c
}

// nextText returns the character and its UTF-8 form.
func (in *urlInput) nextText() (rune, string) {
	for in.s != "" {
		b := in.s[0]
		if b < utf8.RuneSelf {
			text := in.s[:1]
			in.s = in.s[1:]
			if isTabOrNewline(b) {
				continue
			}
			return rune(b), text
		}
		c, size := utf8.DecodeRuneInString(in.s)
		text := in.s[:size]
		in.s = in.s[size:]
		return c, text
	}
	return noChar, ""
}

// peek returns the next character and the input after it.
func (in urlInput) peek() (rune, urlInput) {
	c := in.next()
	return c, in
}

func (in urlInput) startsWith(c rune) bool { return in.next() == c }

// cutDoubleSlash returns the input after "//".
func (in urlInput) cutDoubleSlash() (urlInput, bool) {
	if in.next() == '/' && in.next() == '/' {
		return in, true
	}
	return urlInput{}, false
}

// cutSlashes counts the slashes and backslashes at the start. double: they are "//".
func (in urlInput) cutSlashes() (count int, double bool, rest urlInput) {
	double = true
	for {
		c, after := in.peek()
		if c != '/' && c != '\\' {
			return count, double && count == 2, in
		}
		double = double && c == '/'
		count++
		in = after
	}
}

type parseContext uint8

const (
	inURLParser parseContext = iota
	inSetter
)

type parser struct {
	buf       []byte // the serialization so far
	base      *URL
	violation func(SyntaxViolation)
	context   parseContext
	// fits is nil, or for a long input the function that is asked before each
	// large allocation.
	fits func(size int) bool
}

// largeInput is the length from which ParseWithin asks for the memory.
const largeInput = 32 << 10

// reserve makes buf large enough for the serialization of the input text, but
// for a host that gets longer.
func (p *parser) reserve(text string) bool {
	set := pathSet.add("'")
	if strings.IndexByte(text, '@') >= 0 {
		set = userinfoSet.add("'")
	}
	size := len(text) + 16
	for i := 0; i < len(text); i++ {
		if set.encodes(text[i]) {
			size += 2
		}
	}
	if !p.fits(size) {
		return false
	}
	p.buf = make([]byte, 0, size)
	return true
}

// hostFits asks for the memory to parse the host text. An ASCII host is copied
// at most twice. Another one is also there as runes, and is at its longest
// after its mapping.
func (p *parser) hostFits(text string) bool {
	if p.fits == nil || len(text) < largeInput {
		return true
	}
	n := 2
	for i := 0; i < len(text); i++ {
		if text[i] >= utf8.RuneSelf || text[i] == '%' {
			n = 10
			break
		}
	}
	return p.fits(n * len(text))
}

func (p *parser) report(v SyntaxViolation) {
	if p.violation != nil {
		p.violation(v)
	}
}

func (p *parser) reportIf(v SyntaxViolation, condition bool) {
	if condition && p.violation != nil {
		p.violation(v)
	}
}

func (p *parser) endsWithSlash() bool { return len(p.buf) > 0 && p.buf[len(p.buf)-1] == '/' }

// parseURL is https://url.spec.whatwg.org/#concept-basic-url-parser. The caller stores the serialization, which is in buf.
func (p *parser) parseURL(text string) (*URL, ParseError) {
	trimmed := strings.TrimFunc(text, func(c rune) bool { return 0 <= c && c <= ' ' })
	if p.violation != nil {
		p.reportIf(C0SpaceIgnored, len(trimmed) < len(text))
		p.reportIf(TabOrNewlineIgnored, strings.ContainsAny(trimmed, "\t\n\r"))
	}
	in := urlInput{trimmed}
	if rest, ok := p.parseScheme(in); ok {
		return p.parseWithScheme(rest)
	}
	switch {
	case p.base == nil:
		return nil, RelativeUrlWithoutBase
	case in.startsWith('#'):
		return p.fragmentOnly(in), 0
	case p.base.CannotBeABase():
		return nil, RelativeUrlWithCannotBeABaseBase
	}
	st := schemeTypeOf(p.base.Scheme())
	if st == fileScheme {
		return p.parseFile(in, p.base)
	}
	return p.parseRelative(in, st)
}

func (p *parser) parseScheme(in urlInput) (urlInput, bool) {
	if c, _ := in.peek(); c < 0 || c >= utf8.RuneSelf || !isASCIIAlpha(byte(c)) {
		return in, false
	}
	for {
		switch c := in.next(); {
		case 'a' <= c && c <= 'z' || '0' <= c && c <= '9' || c == '+' || c == '-' || c == '.':
			p.buf = append(p.buf, byte(c))
		case 'A' <= c && c <= 'Z':
			p.buf = append(p.buf, byte(c)+'a'-'A')
		case c == ':':
			return in, true
		default:
			p.buf = p.buf[:0]
			return in, false
		}
	}
}

func (p *parser) parseWithScheme(in urlInput) (*URL, ParseError) {
	schemeEnd := len(p.buf)
	st := schemeTypeOf(string(p.buf))
	p.buf = append(p.buf, ':')
	switch st {
	case fileScheme:
		if p.violation != nil {
			_, ok := in.cutDoubleSlash()
			p.reportIf(ExpectedFileDoubleSlash, !ok)
		}
		base := p.base
		if base != nil && base.Scheme() != "file" {
			base = nil
		}
		p.buf = p.buf[:0]
		return p.parseFile(in, base)
	case specialNotFile:
		// special relative or authority state
		slashes, double, rest := in.cutSlashes()
		if p.base != nil && slashes < 2 && p.base.Scheme() == string(p.buf[:schemeEnd]) {
			p.buf = p.buf[:0]
			return p.parseRelative(in, st)
		}
		// special authority slashes state
		p.reportIf(ExpectedDoubleSlash, !double)
		return p.afterDoubleSlash(rest, st, schemeEnd)
	}
	return p.parseNonSpecial(in, schemeEnd)
}

// parseNonSpecial parses a URL with another scheme than file, http, https, ws, wss, ftp.
func (p *parser) parseNonSpecial(in urlInput, schemeEnd int) (*URL, ParseError) {
	// path or authority state
	if rest, ok := in.cutDoubleSlash(); ok {
		return p.afterDoubleSlash(rest, notSpecial, schemeEnd)
	}
	// Anarchist URL (no authority)
	pathStart := len(p.buf)
	var rest urlInput
	if c, after := in.peek(); c == '/' {
		p.buf = append(p.buf, '/')
		hasHost := false
		rest = p.parsePath(notSpecial, &hasHost, pathStart, after)
	} else {
		rest = p.parseCannotBeABasePath(in)
	}
	return p.withQueryAndFragment(notSpecial, &URL{
		schemeEnd: schemeEnd, usernameEnd: pathStart, hostStart: pathStart, hostEnd: pathStart, pathStart: pathStart,
	}, rest), 0
}

// parseFile: base is nil or a file URL.
func (p *parser) parseFile(in urlInput, base *URL) (*URL, ParseError) {
	const schemeEnd, hostStart = len("file"), len("file://")
	hasHost := false
	first, afterFirst := in.peek()
	if first == '/' || first == '\\' {
		p.reportIf(Backslash, first == '\\')
		// file slash state
		if next, afterNext := afterFirst.peek(); next == '/' || next == '\\' {
			p.reportIf(Backslash, next == '\\')
			// file host state
			p.buf = append(p.buf, "file://"...)
			host, rest, err := p.parseFileHost(afterNext)
			if err != 0 {
				return nil, err
			}
			hostEnd := len(p.buf)
			if host.kind != HostNone {
				hasHost = true
				rest = p.parsePathStart(fileScheme, &hasHost, rest)
			} else {
				p.buf = append(p.buf, '/')
				rest = p.parsePath(fileScheme, &hasHost, hostEnd, rest)
			}
			// A path that starts with a Windows drive letter removes the host.
			if !hasHost {
				p.buf = append(p.buf[:hostStart], p.buf[hostEnd:]...)
				hostEnd = hostStart
				host = parsedHost{}
			}
			u := &URL{schemeEnd: schemeEnd, usernameEnd: hostStart, hostStart: hostStart, hostEnd: hostEnd, hostKind: host.inURL(), pathStart: hostEnd}
			p.parseQueryAndFragment(fileScheme, u, rest)
			return u, 0
		}
		p.buf = append(p.buf, "file://"...)
		hostEnd, kind := hostStart, HostNone
		if base != nil && !startsWithDriveLetterSegment(afterFirst) {
			segment, _, _ := strings.Cut(strings.TrimPrefix(base.Path(), "/"), "/")
			if isNormalizedDriveLetter(segment) {
				p.buf = append(p.buf, '/')
				p.buf = append(p.buf, segment...)
			} else if host, ok := base.Host(); ok {
				p.buf = append(p.buf, host...)
				hostEnd = len(p.buf)
				kind = base.hostKind
			}
		}
		rest := p.parsePath(fileScheme, &hasHost, hostEnd, in)
		u := &URL{schemeEnd: schemeEnd, usernameEnd: hostStart, hostStart: hostStart, hostEnd: hostEnd, hostKind: kind, pathStart: hostEnd}
		p.parseQueryAndFragment(fileScheme, u, rest)
		return u, 0
	}
	if base != nil {
		switch {
		case first == noChar:
			return p.withoutFragment(), 0
		case first == '?':
			return p.queryOnly(fileScheme, in), 0
		case first == '#':
			return p.fragmentOnly(in), 0
		case !startsWithDriveLetterSegment(in):
			p.buf = append(p.buf, base.serialization[:base.pathEnd()]...)
			p.shortenPath(fileScheme, base.pathStart)
			hasHost = true
			rest := p.parsePath(fileScheme, &hasHost, base.pathStart, in)
			u := *base
			return p.withQueryAndFragment(fileScheme, &u, rest), 0
		}
	}
	p.buf = append(p.buf, "file:///"...)
	rest := p.parsePath(fileScheme, &hasHost, hostStart, in)
	u := &URL{schemeEnd: schemeEnd, usernameEnd: hostStart, hostStart: hostStart, hostEnd: hostStart, pathStart: hostStart}
	p.parseQueryAndFragment(fileScheme, u, rest)
	return u, 0
}

// withoutFragment is the base without its fragment.
func (p *parser) withoutFragment() *URL {
	u := *p.base
	end := len(u.serialization)
	if u.fragmentStart >= 0 {
		end = u.fragmentStart
	}
	p.buf = append(p.buf, u.serialization[:end]...)
	u.fragmentStart = -1
	return &u
}

// fragmentOnly is the base with the fragment that in is.
func (p *parser) fragmentOnly(in urlInput) *URL {
	u := p.withoutFragment()
	u.fragmentStart = len(p.buf)
	in.next()
	p.buf = append(p.buf, '#')
	p.parseFragment(in)
	return u
}

// queryOnly is the base with the query and the fragment that in is.
func (p *parser) queryOnly(st schemeType, in urlInput) *URL {
	u := *p.base
	p.buf = append(p.buf, u.serialization[:u.pathEnd()]...)
	p.parseQueryAndFragment(st, &u, in)
	return &u
}

func (p *parser) parseRelative(in urlInput, st schemeType) (*URL, ParseError) {
	base := p.base
	first, afterFirst := in.peek()
	hasHost := true
	var rest urlInput
	switch first {
	case noChar:
		return p.withoutFragment(), 0
	case '?':
		return p.queryOnly(st, in), 0
	case '#':
		return p.fragmentOnly(in), 0
	case '/', '\\':
		slashes, double, afterSlashes := in.cutSlashes()
		if slashes >= 2 {
			p.reportIf(ExpectedDoubleSlash, !double)
			p.buf = append(p.buf, base.serialization[:base.schemeEnd+1]...)
			if after, ok := in.cutDoubleSlash(); ok {
				afterSlashes = after
			}
			return p.afterDoubleSlash(afterSlashes, st, base.schemeEnd)
		}
		p.buf = append(p.buf, base.serialization[:base.pathStart]...)
		p.buf = append(p.buf, '/')
		rest = p.parsePath(st, &hasHost, base.pathStart, afterFirst)
	default:
		p.buf = append(p.buf, base.serialization[:base.pathEnd()]...)
		p.popPath(st, base.pathStart)
		// The path of a special URL always starts with '/'.
		if len(p.buf) == base.pathStart {
			p.buf = append(p.buf, '/')
		}
		rest = p.parsePath(st, &hasHost, base.pathStart, in)
	}
	u := *base
	return p.withQueryAndFragment(st, &u, rest), 0
}

func (p *parser) afterDoubleSlash(in urlInput, st schemeType, schemeEnd int) (*URL, ParseError) {
	p.buf = append(p.buf, "//"...)
	// authority state
	beforeAuthority := len(p.buf)
	usernameEnd, rest, err := p.parseUserinfo(in, st)
	if err != 0 {
		return nil, err
	}
	u := &URL{schemeEnd: schemeEnd, usernameEnd: usernameEnd, hostStart: len(p.buf)}
	hasAuthority := beforeAuthority != len(p.buf)
	// host state
	if rest, err = p.parseHostAndPort(rest, u, st); err != 0 {
		return nil, err
	}
	if u.hostKind == HostNone && hasAuthority {
		return nil, EmptyHost
	}
	// path state
	u.pathStart = len(p.buf)
	hasHost := true
	rest = p.parsePathStart(st, &hasHost, rest)
	return p.withQueryAndFragment(st, u, rest), 0
}

func (p *parser) parseUserinfo(in urlInput, st schemeType) (usernameEnd int, rest urlInput, err ParseError) {
	atCount := -1 // the number of characters before the last '@'
	var afterAt urlInput
	scan := in
loop:
	for count := 0; ; count++ {
		switch c := scan.next(); c {
		case '@':
			if atCount >= 0 {
				p.report(UnencodedAtSign)
			} else {
				p.report(EmbeddedCredentials)
			}
			atCount, afterAt = count, scan
		case '/', '?', '#', noChar:
			break loop
		case '\\':
			if st != notSpecial {
				break loop
			}
		}
	}
	if atCount < 0 {
		return len(p.buf), in, 0
	}
	if atCount == 0 {
		// An '@' with nothing before it needs a host after it.
		if c, _ := afterAt.peek(); c == '/' || c == '?' || c == '#' || c == '\\' && st != notSpecial {
			return 0, in, EmptyHost
		}
		return len(p.buf), afterAt, 0
	}
	usernameEnd = -1
	hasPassword, hasUsername := false, false
	for left := atCount - 1; left >= 0; left-- {
		c, text := in.nextText()
		if c == ':' && usernameEnd < 0 {
			// Start of the password. An empty one adds no colon.
			usernameEnd = len(p.buf)
			if left > 0 {
				p.buf = append(p.buf, ':')
				hasPassword = true
			}
			continue
		}
		if !hasPassword {
			hasUsername = true
		}
		p.checkCodePoint(c, in)
		p.buf = appendPercentEncoded(p.buf, text, &userinfoSet)
	}
	if usernameEnd < 0 {
		usernameEnd = len(p.buf)
	}
	if hasUsername || hasPassword {
		p.buf = append(p.buf, '@')
	}
	return usernameEnd, afterAt, 0
}

func (p *parser) parseHostAndPort(in urlInput, u *URL, st schemeType) (urlInput, ParseError) {
	host, rest, err := p.parseURLHost(in, st)
	if err != 0 {
		return in, err
	}
	p.buf = append(p.buf, host.text...)
	u.hostEnd = len(p.buf)
	u.hostKind = host.inURL()
	c, afterColon := rest.peek()
	if host.text == "" && (c == ':' || st != notSpecial) {
		return in, EmptyHost
	}
	if c == ':' {
		u.port, u.hasPort, rest, err = parsePort(afterColon, string(p.buf[:u.schemeEnd]), p.context)
		if err != 0 {
			return in, err
		}
		if u.hasPort {
			p.buf = append(p.buf, ':')
			p.buf = strconv.AppendUint(p.buf, uint64(u.port), 10)
		}
	}
	return rest, 0
}

// cutHostText cuts the text before the first character that ends, without its tabs and newlines.
func cutHostText(in urlInput, ends func(c byte) bool) (string, urlInput) {
	ignored := false
	i := 0
	for ; i < len(in.s) && !ends(in.s[i]); i++ {
		ignored = ignored || isTabOrNewline(in.s[i])
	}
	host := in.s[:i]
	if ignored {
		host = strings.Map(func(c rune) rune {
			if c < utf8.RuneSelf && isTabOrNewline(byte(c)) {
				return -1
			}
			return c
		}, host)
	}
	return host, urlInput{in.s[i:]}
}

func (p *parser) parseURLHost(in urlInput, st schemeType) (parsedHost, urlInput, ParseError) {
	inBrackets := false
	text, rest := cutHostText(in, func(c byte) bool {
		switch c {
		case ':':
			return !inBrackets
		case '\\':
			return st != notSpecial
		case '/', '?', '#':
			return true
		case '[':
			inBrackets = true
		case ']':
			inBrackets = false
		}
		return false
	})
	parse := parseHost
	if st == notSpecial {
		parse = parseOpaqueHost
	} else if text == "" {
		return parsedHost{}, in, EmptyHost
	}
	if !p.hostFits(text) {
		return parsedHost{}, in, OutOfMemory
	}
	host, err := parse(text)
	return host, rest, err
}

// parseFileHost writes the host of a file URL. The host has the kind HostNone when there is none.
func (p *parser) parseFileHost(in urlInput) (parsedHost, urlInput, ParseError) {
	text, rest := cutHostText(in, func(c byte) bool { return c == '/' || c == '\\' || c == '?' || c == '#' })
	if isDriveLetter(text) {
		return parsedHost{}, in, 0
	}
	if text == "" {
		return parsedHost{}, rest, 0
	}
	if !p.hostFits(text) {
		return parsedHost{}, in, OutOfMemory
	}
	host, err := parseHost(text)
	if err != 0 {
		return host, in, err
	}
	if host.kind == HostDomain && host.text == "localhost" {
		return parsedHost{}, rest, 0
	}
	p.buf = append(p.buf, host.text...)
	return host, rest, 0
}

// parsePort returns ok only for a port that is not the default of the scheme.
func parsePort(in urlInput, scheme string, context parseContext) (port uint16, ok bool, rest urlInput, err ParseError) {
	value, anyDigit := uint32(0), false
	for {
		c, after := in.peek()
		if '0' <= c && c <= '9' {
			if value = value*10 + uint32(c-'0'); value > math.MaxUint16 {
				return 0, false, in, InvalidPort
			}
			anyDigit = true
			in = after
			continue
		}
		if c != noChar && context == inURLParser && c != '/' && c != '\\' && c != '?' && c != '#' {
			return 0, false, in, InvalidPort
		}
		if c != noChar && context == inSetter && !anyDigit {
			return 0, false, in, InvalidPort
		}
		break
	}
	if def, has := defaultPort(scheme); !anyDigit || has && uint32(def) == value {
		return 0, false, in, 0
	}
	return uint16(value), true, in, 0
}

func (p *parser) parsePathStart(st schemeType, hasHost *bool, in urlInput) urlInput {
	pathStart := len(p.buf)
	c, rest := in.peek()
	if st != notSpecial {
		if c == '\\' {
			p.report(Backslash)
		}
		// A special URL always has a non-empty path.
		if !p.endsWithSlash() {
			p.buf = append(p.buf, '/')
			if c == '/' || c == '\\' {
				in = rest
			}
		}
		return p.parsePath(st, hasHost, pathStart, in)
	}
	if c == '?' || c == '#' {
		// The caller handles the query and the fragment.
		return in
	}
	if c != noChar && c != '/' {
		p.buf = append(p.buf, '/')
	}
	return p.parsePath(st, hasHost, pathStart, in)
}

// parsePath appends the segments of the path, which starts at pathStart of buf. It clears *hasHost when a Windows drive letter removes the host.
func (p *parser) parsePath(st schemeType, hasHost *bool, pathStart int, in urlInput) urlInput {
	for {
		segmentStart := len(p.buf)
		endsWithSlash, end := false, false
		s, start, i := in.s, 0, 0
		for !end {
			// Text is encoded in pieces, not by character.
			if i == len(s) {
				p.buf = appendPercentEncoded(p.buf, s[start:], &pathSet)
				in.s = ""
				break
			}
			at := i
			c, size := rune(s[i]), 1
			if c >= utf8.RuneSelf {
				c, size = utf8.DecodeRuneInString(s[i:])
			}
			i += size
			switch {
			case c == '\t' || c == '\n' || c == '\r':
				p.buf = appendPercentEncoded(p.buf, s[start:at], &pathSet)
				start = i
			case c == '/' || c == '\\' && st != notSpecial:
				p.buf = appendPercentEncoded(p.buf, s[start:at], &pathSet)
				p.reportIf(Backslash, c == '\\')
				p.buf = append(p.buf, '/')
				in.s = s[i:]
				endsWithSlash, end = true, true
			case (c == '?' || c == '#') && p.context == inURLParser:
				p.buf = appendPercentEncoded(p.buf, s[start:at], &pathSet)
				in.s = s[at:]
				end = true
			default:
				if p.violation != nil {
					p.checkCodePoint(c, urlInput{s[i:]})
				}
				if st == fileScheme && len(p.buf) == pathStart+3 && isNormalizedDriveLetter(string(p.buf[pathStart+1:])) {
					p.buf = appendPercentEncoded(p.buf, s[start:at], &pathSet)
					start = at
					p.buf = append(p.buf, '/')
					segmentStart++
				}
			}
		}

		segment := p.buf[segmentStart:]
		if endsWithSlash {
			segment = segment[:len(segment)-1]
		}
		switch dots := countDots(segment); {
		case dots == 2:
			// shorten the path
			p.buf = p.buf[:segmentStart]
			if p.endsWithSlash() && p.lastSlashCanBeRemoved(pathStart) {
				p.buf = p.buf[:len(p.buf)-1]
			}
			p.shortenPath(st, pathStart)
			if endsWithSlash && !p.endsWithSlash() {
				p.buf = append(p.buf, '/')
			}
		case dots == 1:
			p.buf = p.buf[:segmentStart]
			if !p.endsWithSlash() {
				p.buf = append(p.buf, '/')
			}
		case st == fileScheme && segmentStart == pathStart+1 && len(segment) == 2 && isDriveLetter(string(segment)):
			segment[1] = ':'
			if *hasHost {
				p.report(FileWithHostAndWindowsDrive)
				*hasHost = false
			}
		}
		if !endsWithSlash {
			break
		}
	}
	if st == fileScheme {
		// Empty segments at the start are removed.
		path := p.buf[pathStart:]
		n := 0
		for n < len(path) && path[n] == '/' {
			n++
		}
		if n == 0 {
			p.buf = append(p.buf, 0)
			path = p.buf[pathStart:]
			copy(path[1:], path)
			path[0] = '/'
		} else {
			p.buf = append(p.buf[:pathStart+1], path[n:]...)
		}
	}
	return in
}

// countDots returns 1 for a single-dot segment, 2 for a double-dot segment and 0 for any other. A dot may be escaped.
func countDots(segment []byte) int {
	if len(segment) > 6 {
		return 0
	}
	n := 0
	for i := 0; i < len(segment); n++ {
		if segment[i] == '.' {
			i++
		} else if i+3 <= len(segment) && segment[i] == '%' && segment[i+1] == '2' && segment[i+2]|0x20 == 'e' {
			i += 3
		} else {
			return 0
		}
	}
	if n > 2 {
		return 0
	}
	return n
}

// lastSlashCanBeRemoved: the slash at the end of buf is neither that of the root nor that after a Windows drive letter.
func (p *parser) lastSlashCanBeRemoved(pathStart int) bool {
	// Slashes before the path need no search, which would make many ".." after a long host quadratic.
	for i := len(p.buf) - 2; i >= pathStart; i-- {
		if p.buf[i] == '/' {
			s := p.buf[i+1:]
			return !startsWithDriveLetter(s)
		}
	}
	return false
}

// shortenPath is https://url.spec.whatwg.org/#shorten-a-urls-path
func (p *parser) shortenPath(st schemeType, pathStart int) {
	if st == fileScheme && len(p.buf) == pathStart+2 && isNormalizedDriveLetter(string(p.buf[pathStart:])) {
		return
	}
	p.popPath(st, pathStart)
}

func (p *parser) popPath(st schemeType, pathStart int) {
	for i := len(p.buf) - 1; i >= pathStart; i-- {
		if p.buf[i] == '/' {
			// A Windows drive letter stays.
			if segment := p.buf[i+1:]; !(st == fileScheme && len(segment) == 2 && isNormalizedDriveLetter(string(segment))) {
				p.buf = p.buf[:i+1]
			}
			return
		}
	}
}

func (p *parser) parseCannotBeABasePath(in urlInput) urlInput {
	for {
		before := in
		c, text := in.nextText()
		if c == noChar {
			return in
		}
		if (c == '?' || c == '#') && p.context == inURLParser {
			return before
		}
		p.checkCodePoint(c, in)
		p.buf = appendPercentEncoded(p.buf, text, &controlsSet)
	}
}

// withQueryAndFragment completes u, which has everything up to the start of the path.
func (p *parser) withQueryAndFragment(st schemeType, u *URL, rest urlInput) *URL {
	// Without a host, a path that starts with "//" is written after "/.", or it would look like an authority.
	switch schemeEnd := u.schemeEnd; {
	case u.pathStart == schemeEnd+1:
		if path := p.buf[u.pathStart:]; len(path) >= 2 && path[0] == '/' && path[1] == '/' {
			p.buf = append(p.buf, 0, 0)
			path = p.buf[u.pathStart:]
			copy(path[2:], path)
			path[0], path[1] = '/', '.'
			u.pathStart += 2
		}
	case u.pathStart == schemeEnd+3 && string(p.buf[schemeEnd:u.pathStart]) == ":/.":
		// The path of the base needed that; perhaps this one does not.
		if len(p.buf) == u.pathStart+1 || p.buf[u.pathStart+1] != '/' {
			p.buf = append(p.buf[:schemeEnd+1], p.buf[u.pathStart:]...)
			u.pathStart -= 2
		}
	}
	p.parseQueryAndFragment(st, u, rest)
	return u
}

// parseQueryAndFragment: in is empty or starts with '?' or '#'.
func (p *parser) parseQueryAndFragment(st schemeType, u *URL, in urlInput) {
	u.queryStart, u.fragmentStart = -1, -1
	c := in.next()
	if c == '?' {
		u.queryStart = len(p.buf)
		p.buf = append(p.buf, '?')
		c, in = p.parseQuery(st, in)
	}
	if c == '#' {
		u.fragmentStart = len(p.buf)
		p.buf = append(p.buf, '#')
		p.parseFragment(in)
	}
}

// parseQuery returns '#' and the input after it if there is a fragment.
func (p *parser) parseQuery(st schemeType, in urlInput) (rune, urlInput) {
	set := &querySet
	if st != notSpecial {
		set = &specialQuerySet
	}
	query, fragment, found := strings.Cut(in.s, "#")
	p.appendText(query, set, false)
	if !found {
		return noChar, urlInput{}
	}
	return '#', urlInput{fragment}
}

func (p *parser) parseFragment(in urlInput) { p.appendText(in.s, &fragmentSet, true) }

// appendText appends a query or a fragment without its tabs and newlines.
func (p *parser) appendText(s string, set *asciiSet, isFragment bool) {
	if p.violation != nil {
		rest := urlInput{s}
		for c := rest.next(); c != noChar; c = rest.next() {
			if c == 0 && isFragment {
				p.report(NullInFragment)
			} else {
				p.checkCodePoint(c, rest)
			}
		}
	}
	for {
		i := strings.IndexAny(s, "\t\n\r")
		if i < 0 {
			break
		}
		p.buf = appendPercentEncoded(p.buf, s[:i], set)
		s = s[i+1:]
	}
	p.buf = appendPercentEncoded(p.buf, s, set)
}

func (p *parser) checkCodePoint(c rune, rest urlInput) {
	if p.violation == nil {
		return
	}
	if c == '%' {
		a, b := rest.next(), rest.next()
		if !isHexRune(a) || !isHexRune(b) {
			p.violation(PercentDecode)
		}
	} else if !isURLCodePoint(c) {
		p.violation(NonUrlCodePoint)
	}
}

func isHexRune(c rune) bool {
	if c < 0 || c >= utf8.RuneSelf {
		return false
	}
	_, ok := hexDigit(byte(c))
	return ok
}

// isURLCodePoint is https://url.spec.whatwg.org/#url-code-points, except that the original leaves out U+E0000 to U+E0FFF.
func isURLCodePoint(c rune) bool {
	if c < utf8.RuneSelf {
		return 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' || strings.IndexByte("!$&'()*+,-./:;=?@_~", byte(c)) >= 0
	}
	return c >= 0xA0 && !(0xD800 <= c && c <= 0xDFFF) && !(0xFDD0 <= c && c <= 0xFDEF) && c&0xFFFE != 0xFFFE && !(0xE0000 <= c && c <= 0xE0FFF)
}

// isDriveLetter: s is a letter and ':' or '|'.
func isDriveLetter(s string) bool {
	return len(s) == 2 && isASCIIAlpha(s[0]) && (s[1] == ':' || s[1] == '|')
}

func isNormalizedDriveLetter(s string) bool { return isDriveLetter(s) && s[1] == ':' }

func startsWithDriveLetter(s []byte) bool {
	return len(s) >= 2 && isASCIIAlpha(s[0]) && (s[1] == ':' || s[1] == '|') && (len(s) == 2 || s[2] == '/' || s[2] == '\\' || s[2] == '?' || s[2] == '#')
}

// startsWithDriveLetterSegment is https://url.spec.whatwg.org/#start-with-a-windows-drive-letter
func startsWithDriveLetterSegment(in urlInput) bool {
	a, b, c := in.next(), in.next(), in.next()
	return 0 <= a && a < utf8.RuneSelf && isASCIIAlpha(byte(a)) && (b == ':' || b == '|') &&
		(c == noChar || c == '/' || c == '\\' || c == '?' || c == '#')
}

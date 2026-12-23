// Package weburl parses, serializes and changes URLs as the URL standard (https://url.spec.whatwg.org) says and as the Rust crate url 2.5.8
// does, on which pydantic-core is built: the same results, the same errors, the same syntax violations. It includes the processing of
// international domain names (UTS 46, Unicode 15.1) of the crate idna 1.1.0.
//
// Strings are expected to be valid UTF-8. The time to parse a URL is linear in its length.
package weburl

import (
	"math"
	"strconv"
	"strings"
	"unsafe"
)

// This file is a translation of the parts of url 2.5.8, src/lib.rs (rust-url, MIT OR Apache-2.0), that pydantic-core uses.

// URL is a parsed URL: its serialization and the places of the components in it.
type URL struct {
	serialization string

	// scheme ":" [ "//" [ username [ ":" password ] "@" ] host [ ":" port ] ] path [ "?" query ] [ "#" fragment ]
	schemeEnd     int // before ':'
	usernameEnd   int // before ':' (if a password is given) or '@' (if a username is given)
	hostStart     int
	hostEnd       int
	pathStart     int // before the initial '/', if there is one
	queryStart    int // before '?', or -1
	fragmentStart int // before '#', or -1
	hostKind      HostKind
	hasPort       bool
	port          uint16
}

// Parse parses an absolute URL. The error is a ParseError.
func Parse(input string) (*URL, error) { return ParseWith(input, nil, nil) }

// ParseWith parses input, which may be relative if there is a base. violation is called for each syntax violation; it may be nil.
func ParseWith(input string, base *URL, violation func(SyntaxViolation)) (*URL, error) {
	return ParseWithin(input, base, violation, nil)
}

// ParseWithin is ParseWith with a function that says whether an allocation of so many bytes may be made. For a long input it is asked
// before the parser copies; when it says no, the error is OutOfMemory.
func ParseWithin(input string, base *URL, violation func(SyntaxViolation), fits func(size int) bool) (*URL, error) {
	p := parser{base: base, violation: violation, context: inURLParser}
	if fits != nil && len(input) >= largeInput {
		p.fits = fits
		if !p.reserve(input) {
			return nil, OutOfMemory
		}
	} else {
		var space [128]byte
		p.buf = space[:0]
	}
	u, err := p.parseURL(input)
	if err != 0 {
		return nil, err
	}
	n := len(p.buf)
	if int64(n) > math.MaxUint32 {
		return nil, Overflow
	}
	if p.fits != nil && n > 0 && cap(p.buf)-n <= n/8 {
		u.serialization = unsafe.String(&p.buf[0], n) // nothing changes it any more
		return u, nil
	}
	if p.fits != nil && !fits(n) {
		return nil, OutOfMemory
	}
	u.serialization = string(p.buf)
	return u, nil
}

// String returns the serialization.
func (u *URL) String() string { return u.serialization }

// Scheme returns the scheme in lower case, without the colon.
func (u *URL) Scheme() string { return u.serialization[:u.schemeEnd] }

// IsSpecial: the scheme is http, https, ws, wss, ftp or file.
func (u *URL) IsSpecial() bool { return schemeTypeOf(u.Scheme()) != notSpecial }

// HasAuthority: "://" follows the scheme.
func (u *URL) HasAuthority() bool { return strings.HasPrefix(u.serialization[u.schemeEnd:], "://") }

// CannotBeABase: the path is opaque, as in "mailto:x@example.com".
func (u *URL) CannotBeABase() bool {
	return !strings.HasPrefix(u.serialization[u.schemeEnd+1:], "/")
}

// Username returns the percent-encoded username, or "".
func (u *URL) Username() string {
	if start := u.schemeEnd + len("://"); u.HasAuthority() && u.usernameEnd > start {
		return u.serialization[start:u.usernameEnd]
	}
	return ""
}

// Password returns the percent-encoded password, if there is one.
func (u *URL) Password() (string, bool) {
	// This ':' is not the one before a port, because a host cannot be empty then.
	if u.HasAuthority() && u.usernameEnd != len(u.serialization) && u.serialization[u.usernameEnd] == ':' && u.usernameEnd < u.hostStart-1 {
		return u.serialization[u.usernameEnd+1 : u.hostStart-1], true
	}
	return "", false
}

// HostKind returns what the host is, HostNone if there is none.
func (u *URL) HostKind() HostKind { return u.hostKind }

// HasHost: there is a host, which is not empty.
func (u *URL) HasHost() bool { return u.hostKind != HostNone }

// Host returns the serialization of the host, an IPv6 address in brackets.
func (u *URL) Host() (string, bool) {
	if u.hostKind == HostNone {
		return "", false
	}
	return u.serialization[u.hostStart:u.hostEnd], true
}

// Port returns the port if it is given and not the default of the scheme.
func (u *URL) Port() (uint16, bool) { return u.port, u.hasPort }

// PortOrKnownDefault returns the port, or that of the scheme.
func (u *URL) PortOrKnownDefault() (uint16, bool) {
	if u.hasPort {
		return u.port, true
	}
	return defaultPort(u.Scheme())
}

func (u *URL) pathEnd() int {
	if u.queryStart >= 0 {
		return u.queryStart
	}
	if u.fragmentStart >= 0 {
		return u.fragmentStart
	}
	return len(u.serialization)
}

// PathRange returns where the path is in the serialization.
func (u *URL) PathRange() (start, end int) { return u.pathStart, u.pathEnd() }

// Path returns the percent-encoded path.
func (u *URL) Path() string { return u.serialization[u.pathStart:u.pathEnd()] }

// Query returns the percent-encoded query without the question mark.
func (u *URL) Query() (string, bool) {
	if u.queryStart < 0 {
		return "", false
	}
	end := len(u.serialization)
	if u.fragmentStart >= 0 {
		end = u.fragmentStart
	}
	return u.serialization[u.queryStart+1 : end], true
}

// Fragment returns the percent-encoded fragment without the number sign.
func (u *URL) Fragment() (string, bool) {
	if u.fragmentStart < 0 {
		return "", false
	}
	return u.serialization[u.fragmentStart+1:], true
}

// move adds n to the places of the query and the fragment.
func (u *URL) move(n int) {
	if u.queryStart >= 0 {
		u.queryStart += n
	}
	if u.fragmentStart >= 0 {
		u.fragmentStart += n
	}
}

// SetPath replaces the path.
func (u *URL) SetPath(path string) {
	end := u.pathEnd()
	afterPath := u.serialization[end:]
	opaque := !strings.HasPrefix(u.serialization[u.schemeEnd+1:end], "/")
	p := parser{context: inSetter, buf: append(make([]byte, 0, len(u.serialization)+len(path)), u.serialization[:u.pathStart]...)}
	if opaque {
		if strings.HasPrefix(path, "/") {
			p.buf = append(p.buf, "%2F"...)
			path = path[1:]
		}
		p.parseCannotBeABasePath(urlInput{path})
	} else {
		hasHost := true
		p.parsePathStart(schemeTypeOf(u.Scheme()), &hasHost, urlInput{path})
	}
	u.move(len(p.buf) - end)
	u.serialization = string(append(p.buf, afterPath...))
}

// SetPort sets or removes (ok is false) the port. It returns false for a URL that cannot have one: without a host, or with the scheme file.
func (u *URL) SetPort(port uint16, ok bool) bool {
	if !u.HasHost() || u.Scheme() == "file" {
		return false
	}
	if def, has := defaultPort(u.Scheme()); ok && has && port == def {
		port, ok = 0, false
	}
	u.setPort(port, ok)
	return true
}

func (u *URL) setPort(port uint16, ok bool) {
	if ok == u.hasPort && port == u.port {
		return
	}
	text := ""
	if ok {
		text = ":" + strconv.Itoa(int(port))
	}
	u.serialization = u.serialization[:u.hostEnd] + text + u.serialization[u.pathStart:]
	u.move(u.hostEnd + len(text) - u.pathStart)
	u.pathStart = u.hostEnd + len(text)
	u.port, u.hasPort = port, ok
}

// SetHost replaces the host. What follows a colon in host is ignored, except in brackets. The error is a ParseError; then nothing is changed.
func (u *URL) SetHost(host string) error {
	if u.CannotBeABase() {
		return SetHostOnCannotBeABaseUrl
	}
	st := schemeTypeOf(u.Scheme())
	if host == "" && st == specialNotFile {
		return EmptyHost
	}
	if !strings.HasPrefix(host, "[") || !strings.HasSuffix(host, "]") {
		if colon := strings.IndexByte(host, ':'); colon == 0 {
			return InvalidDomainCharacter
		} else if colon > 0 {
			host = host[:colon]
		}
	}
	parse := parseHost
	if st == notSpecial {
		parse = parseOpaqueHost
	}
	h, err := parse(host)
	if err != 0 {
		return err
	}
	u.setHost(h)
	return nil
}

func (u *URL) setHost(h parsedHost) {
	before, after := u.serialization[:u.hostStart], u.serialization[u.hostEnd:]
	if !u.HasAuthority() {
		// The path may have "/." before it, which kept it from looking like an authority; it stays, as in the original.
		before = u.serialization[:u.schemeEnd+1] + "//"
		u.usernameEnd += 2
		u.hostStart += 2
	}
	u.serialization = before + h.text + after
	n := u.hostStart + len(h.text) - u.hostEnd
	u.hostEnd += n
	u.pathStart += n
	u.move(n)
	u.hostKind = h.inURL()
}

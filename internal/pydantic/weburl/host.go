package weburl

import (
	"math"
	"strconv"
	"strings"
)

// This file is a translation of url 2.5.8, src/host.rs (rust-url, MIT OR Apache-2.0).

// HostKind says what the host of a URL is.
type HostKind uint8

const (
	HostNone HostKind = iota
	HostDomain
	HostIPv4
	HostIPv6
)

// parsedHost is a host with its serialization. A domain may be empty.
type parsedHost struct {
	kind HostKind
	text string
}

// inURL is the kind that a URL keeps: an empty domain is no host.
func (h parsedHost) inURL() HostKind {
	if h.text == "" {
		return HostNone
	}
	return h.kind
}

// parseHost parses the host of a special URL: https://url.spec.whatwg.org/#host-parsing
func parseHost(input string) (parsedHost, ParseError) {
	if strings.HasPrefix(input, "[") {
		return parseBracketedHost(input)
	}
	domain, ok := DomainToASCII(percentDecode(input))
	if !ok {
		return parsedHost{}, IdnaError
	}
	if domain == "" {
		return parsedHost{}, EmptyHost
	}
	if !endsInANumber(domain) {
		return parsedHost{HostDomain, domain}, 0
	}
	ip, ok := parseIPv4(domain)
	if !ok {
		return parsedHost{}, InvalidIpv4Address
	}
	text := make([]byte, 0, 15)
	for shift := 24; shift >= 0; shift -= 8 {
		text = strconv.AppendUint(text, uint64(ip>>shift&255), 10)
		if shift > 0 {
			text = append(text, '.')
		}
	}
	return parsedHost{HostIPv4, string(text)}, 0
}

// parseOpaqueHost parses the host of any other URL: https://url.spec.whatwg.org/#concept-opaque-host-parser
func parseOpaqueHost(input string) (parsedHost, ParseError) {
	if strings.HasPrefix(input, "[") {
		return parseBracketedHost(input)
	}
	if strings.ContainsAny(input, "\x00\t\n\r #/:<>?@[\\]^|") {
		return parsedHost{}, InvalidDomainCharacter
	}
	return parsedHost{HostDomain, string(appendPercentEncoded(nil, input, &controlsSet))}, 0
}

func parseBracketedHost(input string) (parsedHost, ParseError) {
	if len(input) < 2 || input[len(input)-1] != ']' {
		return parsedHost{}, InvalidIpv6Address
	}
	pieces, ok := parseIPv6(input[1 : len(input)-1])
	if !ok {
		return parsedHost{}, InvalidIpv6Address
	}
	text := append(make([]byte, 0, 41), '[')
	text = appendIPv6(text, &pieces)
	return parsedHost{HostIPv6, string(append(text, ']'))}, 0
}

// appendIPv6 is https://url.spec.whatwg.org/#concept-ipv6-serializer
func appendIPv6(dst []byte, pieces *[8]uint16) []byte {
	compressStart, compressEnd := longestZeroSequence(pieces)
	for i := 0; i < 8; i++ {
		if i == compressStart {
			dst = append(dst, ':')
			if i == 0 {
				dst = append(dst, ':')
			}
			if compressEnd == 8 {
				break
			}
			i = compressEnd
		}
		dst = strconv.AppendUint(dst, uint64(pieces[i]), 16)
		if i < 7 {
			dst = append(dst, ':')
		}
	}
	return dst
}

// longestZeroSequence returns the first of the longest runs of zeros, or -1 when no run has two of them.
func longestZeroSequence(pieces *[8]uint16) (start, end int) {
	start, end = -1, 0
	for i := 0; i < 8; i++ {
		if pieces[i] != 0 {
			continue
		}
		j := i + 1
		for j < 8 && pieces[j] == 0 {
			j++
		}
		if j-i >= 2 && (start < 0 || j-i > end-start) {
			start, end = i, j
		}
		i = j
	}
	return start, end
}

func allDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || '9' < s[i] {
			return false
		}
	}
	return true
}

// endsInANumber is https://url.spec.whatwg.org/#ends-in-a-number-checker
func endsInANumber(domain string) bool {
	last := strings.TrimSuffix(domain, ".")
	last = last[strings.LastIndexByte(last, '.')+1:]
	if last != "" && allDigits(last) {
		return true
	}
	_, ok := parseIPv4Number(last)
	return ok
}

// parseIPv4Number is https://url.spec.whatwg.org/#ipv4-number-parser. A valid number that does not fit into 32 bits gives a larger value.
func parseIPv4Number(s string) (uint64, bool) {
	if s == "" {
		return 0, false
	}
	base := uint64(10)
	if strings.HasPrefix(s, "0x") || strings.HasPrefix(s, "0X") {
		s, base = s[2:], 16
	} else if len(s) >= 2 && s[0] == '0' {
		s, base = s[1:], 8
	}
	n := uint64(0)
	for i := 0; i < len(s); i++ {
		d, ok := hexDigit(s[i])
		if !ok || uint64(d) >= base {
			return 0, false
		}
		if n = n*base + uint64(d); n > math.MaxUint32 {
			n = math.MaxUint32 + 1
		}
	}
	return n, true
}

// parseIPv4 is https://url.spec.whatwg.org/#concept-ipv4-parser
func parseIPv4(domain string) (uint32, bool) {
	domain = strings.TrimSuffix(domain, ".")
	var ip uint64
	for n := 0; n < 4; n++ {
		part, rest, more := strings.Cut(domain, ".")
		v, ok := parseIPv4Number(part)
		if !ok {
			return 0, false
		}
		if !more {
			// the last number fills the rest of the address
			if v > math.MaxUint32>>(8*n) {
				return 0, false
			}
			return uint32(ip + v), true
		}
		if v > 255 {
			return 0, false
		}
		ip += v << (8 * (3 - n))
		domain = rest
	}
	return 0, false
}

// parseIPv6 is https://url.spec.whatwg.org/#concept-ipv6-parser
func parseIPv6(s string) (pieces [8]uint16, ok bool) {
	piece, compress := 0, -1
	i := 0
	if len(s) < 2 {
		return pieces, false
	}
	if s[0] == ':' {
		if s[1] != ':' {
			return pieces, false
		}
		i = 2
		piece = 1
		compress = 1
	}
	isIPv4 := false
	for i < len(s) {
		if piece == 8 {
			return pieces, false
		}
		if s[i] == ':' {
			if compress >= 0 {
				return pieces, false
			}
			i++
			piece++
			compress = piece
			continue
		}
		start := i
		value := uint16(0)
		for i < len(s) && i < start+4 {
			d, ok := hexDigit(s[i])
			if !ok {
				break
			}
			value = value<<4 | uint16(d)
			i++
		}
		if i < len(s) {
			switch s[i] {
			case '.':
				if i == start || piece > 6 {
					return pieces, false
				}
				i = start
				isIPv4 = true
			case ':':
				i++
				if i == len(s) {
					return pieces, false
				}
			default:
				return pieces, false
			}
		}
		if isIPv4 {
			break
		}
		pieces[piece] = value
		piece++
	}
	if isIPv4 {
		seen := 0
		for i < len(s) {
			if seen > 0 {
				if seen >= 4 || s[i] != '.' {
					return pieces, false
				}
				i++
			}
			v := -1
			for ; i < len(s) && '0' <= s[i] && s[i] <= '9'; i++ {
				d := int(s[i] - '0')
				switch {
				case v < 0:
					v = d
				case v == 0:
					return pieces, false // no leading zero
				default:
					if v = v*10 + d; v > 255 {
						return pieces, false
					}
				}
			}
			if v < 0 {
				return pieces, false
			}
			pieces[piece] = pieces[piece]<<8 + uint16(v)
			seen++
			if seen == 2 || seen == 4 {
				piece++
			}
		}
		if seen != 4 {
			return pieces, false
		}
	}
	if compress >= 0 {
		for swaps, to := piece-compress, 7; swaps > 0; swaps, to = swaps-1, to-1 {
			from := compress + swaps - 1
			pieces[to], pieces[from] = pieces[from], pieces[to]
		}
	} else if piece != 8 {
		return pieces, false
	}
	return pieces, true
}

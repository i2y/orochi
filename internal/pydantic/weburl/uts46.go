package weburl

import (
	"slices"
	"strings"
	"unicode/utf8"
)

// This file is a translation of idna 1.1.0, src/uts46.rs and src/lib.rs (rust-url, MIT OR Apache-2.0). Differences: what the original writes into a
// sink is appended to a slice, and the output that is the input itself is found by the same rules, but returned as an ordinary string.

// Limits of ICU4C against quadratic work: https://unicode-org.atlassian.net/browse/ICU-13727
const (
	punycodeDecodeMaxInput = 2000
	punycodeEncodeMaxInput = 1000
)

// asciiDenyList is the set of the ASCII characters that a domain may not have. The upper-case letters are always in it: they are mapped.
type asciiDenyList = asciiSet

const upperASCII = "ABCDEFGHIJKLMNOPQRSTUVWXYZ"

var (
	denyNothing = asciiDenyList{}.add(upperASCII)
	// UseSTD3ASCIIRules: all but letters, digits, hyphens and dots
	denySTD3 = asciiDenyList{0xFFFFFFFF, 1 << 63}.add(upperASCII + " !\"#$%&'()*+,/:;<=>?@[\\]^_`{|}~")
	// https://url.spec.whatwg.org/#forbidden-domain-code-point
	denyURL = asciiDenyList{0xFFFFFFFF, 1 << 63}.add(upperASCII + " %#/:<>?@[\\]^|")
)

type hyphensMode uint8

const (
	hyphensAllow          hyphensMode = iota
	hyphensCheckFirstLast             // not at the ends of a label
	hyphensCheck                      // nor at the third and fourth place
)

type dnsLengthMode uint8

const (
	dnsLengthIgnore dnsLengthMode = iota
	dnsLengthVerifyAllowRootDot
	dnsLengthVerify
)

type processResult uint8

const (
	processPassthrough   processResult = iota // the input is the output
	processWrote                              // the sink has the output
	processValidityError                      // there is an error; without failFast the sink marks it with U+FFFD
)

// asciiLabel is what is known of a label of the input that is ASCII already.
type asciiLabel struct {
	kind asciiLabelKind
	text string
}

type asciiLabelKind uint8

const (
	labelOther asciiLabelKind = iota
	labelMixedCaseASCII
	labelMixedCasePunycode
)

func hasPunycodePrefix(s string) bool {
	return len(s) >= 4 && s[0]|0x20 == 'x' && s[1]|0x20 == 'n' && s[2] == '-' && s[3] == '-'
}

func isPassthroughASCIILabel(label string) bool {
	if len(label) >= 4 && label[2] == '-' && label[3] == '-' {
		return false
	}
	if label == "" {
		return true
	}
	// The first and the last character are checked more strictly, in case this is a label of a bidi domain name.
	if label[0] < 'a' || 'z' < label[0] {
		return false
	}
	for i := 1; i < len(label); i++ {
		if b := label[i]; !('a' <= b && b <= 'z' || '0' <= b && b <= '9' || b == '-') {
			return false
		}
	}
	return label[len(label)-1] != '-'
}

// splitASCIIPrefix splits label before the last ASCII character that comes before the first other one: a combining character may combine with it.
func splitASCIIPrefix(label string) (ascii, rest string) {
	for i := 0; i < len(label); i++ {
		if label[i] >= utf8.RuneSelf {
			if i == 0 {
				return "", label
			}
			return label[:i-1], label[i-1:]
		}
	}
	return label, ""
}

func denyLowerCased(c rune, deny *asciiDenyList) rune {
	if c < utf8.RuneSelf && deny.encodes(byte(c)) {
		return utf8.RuneError
	}
	return c
}

func denyMixedCase(b byte, deny *asciiDenyList) rune {
	if !deny.encodes(b) {
		return rune(b)
	}
	if 'A' <= b && b <= 'Z' {
		return rune(b + 'a' - 'A')
	}
	return utf8.RuneError
}

func isASCIIRunes(label []rune) bool {
	for _, c := range label {
		if c >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

// verifyDNSLength does the check VerifyDNSLength on an ASCII domain name.
func verifyDNSLength(domain string, allowTrailingDot bool) bool {
	if without, ok := strings.CutSuffix(domain, "."); ok {
		if !allowTrailingDot {
			return false
		}
		domain = without
	}
	if len(domain) > 253 {
		return false
	}
	for label := range strings.SplitSeq(domain, ".") {
		if label == "" || len(label) > 63 {
			return false
		}
	}
	return true
}

func toASCII(domain string, deny *asciiDenyList, hyphens hyphensMode, dnsLength dnsLengthMode) (string, bool) {
	var sink []byte
	switch process(domain, deny, hyphens, true, func([]rune, []rune, bool) bool { return false }, &sink, nil) {
	case processWrote:
		domain = string(sink)
	case processValidityError:
		return "", false
	}
	if dnsLength != dnsLengthIgnore && !verifyDNSLength(domain, dnsLength == dnsLengthVerifyAllowRootDot) {
		return "", false
	}
	return domain, true
}

// toUnicode has output for a name with errors too: there U+FFFD marks them.
func toUnicode(domain string, deny *asciiDenyList, hyphens hyphensMode) (string, bool) {
	var sink []byte
	switch process(domain, deny, hyphens, false, func([]rune, []rune, bool) bool { return true }, &sink, nil) {
	case processWrote:
		return string(sink), true
	case processValidityError:
		return string(sink), false
	}
	return domain, true
}

// DomainToASCII is https://url.spec.whatwg.org/#concept-domain-to-ascii with the check for forbidden domain code points. domain may be invalid UTF-8,
// which is an error.
func DomainToASCII(domain string) (string, bool) {
	return toASCII(domain, &denyURL, hyphensAllow, dnsLengthIgnore)
}

// DomainToUnicode is https://url.spec.whatwg.org/#concept-domain-to-unicode without a deny list. In case of an error the result has U+FFFD where the
// errors are.
func DomainToUnicode(domain string) (string, bool) {
	return toUnicode(domain, &denyNothing, hyphensAllow)
}

// labelWriter writes the labels of a name. As long as the output is a prefix of the input, it only counts.
type labelWriter struct {
	domain  string
	sink    *[]byte
	upTo    int  // the length of that prefix
	flushed bool // the prefix has been written
}

func (w *labelWriter) flush() {
	if !w.flushed {
		w.flushed = true
		*w.sink = append(*w.sink, w.domain[:w.upTo]...)
	}
}

func (w *labelWriter) dot() {
	if w.flushed {
		*w.sink = append(*w.sink, '.')
	} else {
		w.upTo++
	}
}

func (w *labelWriter) mixedCase(label string) {
	upper := strings.IndexFunc(label, func(c rune) bool { return 'A' <= c && c <= 'Z' })
	if upper < 0 {
		if w.flushed {
			*w.sink = append(*w.sink, label...)
		} else {
			w.upTo += len(label)
		}
		return
	}
	if !w.flushed {
		w.upTo += upper
		w.flush()
		label = label[upper:]
	}
	for i := 0; i < len(label); i++ {
		b := label[i]
		if 'A' <= b && b <= 'Z' {
			b += 'a' - 'A'
		}
		*w.sink = append(*w.sink, b)
	}
}

func (w *labelWriter) runes(label []rune) {
	w.flush()
	for _, c := range label {
		*w.sink = utf8.AppendRune(*w.sink, c)
	}
}

func (w *labelWriter) punycode(label []rune) {
	w.flush()
	*w.sink = append(*w.sink, "xn--"...)
	// no overflow: checkLabel limits the length of the label
	*w.sink, _ = appendPunycode(*w.sink, label)
}

func (w *labelWriter) isWholeInput() bool { return !w.flushed && w.upTo == len(w.domain) }

// cutLabel is strings.Cut with a dot.
func cutLabel(s []rune) (label, rest []rune, found bool) {
	if i := slices.Index(s, '.'); i >= 0 {
		return s[:i], s[i+1:], true
	}
	return s, nil, false
}

// process is the core of both operations. outputUnicode decides whether a label with other than ASCII characters is written as it is or as Punycode;
// it gets the label, the last label of the name, and whether the name is a bidi domain name. asciiSink gets the ToASCII form if there was no error
// and sink got other than ASCII characters.
func process(domain string, deny *asciiDenyList, hyphens hyphensMode, failFast bool, outputUnicode func(label, tld []rune, isBidi bool) bool,
	sink, asciiSink *[]byte) processResult {
	// Most names have only lower-case letters and dots.
	labelStart := 0
	for i := 0; ; i++ {
		if i == len(domain) {
			return processPassthrough
		}
		if b := domain[i]; b == '.' {
			labelStart = i + 1
		} else if b < 'a' || 'z' < b {
			break
		}
	}
	p := processor{domain: domain, deny: deny, hyphens: hyphens, failFast: failFast}
	if !p.run(labelStart) {
		return processValidityError
	}
	if p.passthrough == len(domain) {
		return processPassthrough
	}

	tld := p.buf
	if len(tld) > 0 && tld[len(tld)-1] == '.' {
		tld = tld[:len(tld)-1]
	}
	for i := len(tld) - 1; i >= 0; i-- {
		if tld[i] == '.' {
			tld = tld[i+1:]
			break
		}
	}

	hadUnicode := false
	w := labelWriter{domain: domain, sink: sink, upTo: p.passthrough}
	rest, more := p.buf, true
	for n := 0; more; n++ {
		var label []rune
		label, rest, more = cutLabel(rest)
		if n > 0 {
			w.dot()
			if w.isWholeInput() {
				return processPassthrough
			}
		}
		var known asciiLabel
		if n < len(p.labels) {
			known = p.labels[n]
		}
		switch {
		case known.kind == labelMixedCaseASCII:
			w.mixedCase(known.text)
			if w.isWholeInput() {
				return processPassthrough
			}
			continue
		case isASCIIRunes(label) || slices.Contains(label, utf8.RuneError):
			w.runes(label)
			continue
		}
		if outputUnicode(label, tld, p.isBidi) {
			hadUnicode = true
			w.runes(label)
		} else if known.kind == labelMixedCasePunycode {
			w.mixedCase(known.text)
			if w.isWholeInput() {
				return processPassthrough
			}
		} else {
			w.punycode(label)
		}
	}
	if p.hadErrors {
		return processValidityError
	}
	if hadUnicode && asciiSink != nil {
		w := labelWriter{domain: domain, sink: asciiSink, upTo: p.passthrough}
		rest, more := p.buf, true
		for n := 0; more; n++ {
			var label []rune
			label, rest, more = cutLabel(rest)
			if n > 0 {
				w.dot()
			}
			var known asciiLabel
			if n < len(p.labels) {
				known = p.labels[n]
			}
			switch {
			case known.kind == labelMixedCaseASCII:
				w.mixedCase(known.text)
			case isASCIIRunes(label):
				w.runes(label)
			case known.kind == labelMixedCasePunycode:
				w.mixedCase(known.text)
			default:
				w.punycode(label)
			}
		}
		w.flush()
	}
	return processWrote
}

type processor struct {
	domain   string
	deny     *asciiDenyList
	hyphens  hyphensMode
	failFast bool

	passthrough int          // so many bytes of domain are output as they are
	buf         []rune       // the labels after them, mapped, normalized and decoded
	labels      []asciiLabel // one for each label of buf
	isBidi      bool
	hadErrors   bool
}

// fail notes an error at *c. It reports whether the work ends here.
func (p *processor) fail(c *rune) bool {
	p.hadErrors = true
	if c != nil {
		*c = utf8.RuneError
	}
	return p.failFast
}

// run returns false when there is an error and failFast is set. tailStart is the start of the first label that is not all lower-case letters.
func (p *processor) run(tailStart int) bool {
	denyDot := p.deny.add(".")
	p.passthrough = tailStart
	seenLabel, inPrefix := false, true
	for label := range strings.SplitSeq(p.domain[tailStart:], ".") {
		if inPrefix && isPassthroughASCIILabel(label) {
			if seenLabel {
				p.passthrough++
			}
			seenLabel = true
			p.passthrough += len(label)
			continue
		}
		if seenLabel {
			if inPrefix {
				p.passthrough++
			} else {
				p.buf = append(p.buf, '.')
			}
		}
		seenLabel = true
		inPrefix = false
		if !p.label(label, &denyDot) {
			return false
		}
	}
	p.isBidi = isBidiDomain(p.buf)
	return !p.isBidi || p.checkBidi()
}

// label appends the processed form of a label of the input, which may have several labels when a character is mapped to a dot.
func (p *processor) label(label string, denyDot *asciiDenyList) bool {
	start := len(p.buf)
	if label == "" {
		p.labels = append(p.labels, asciiLabel{labelMixedCaseASCII, label})
		return true
	}
	ascii, other := splitASCIIPrefix(label)
	plain := false // the label is ASCII and not Punycode
	if other == "" {
		if !hasPunycodePrefix(ascii) {
			plain = true
		} else if ascii[len(ascii)-1] != '-' && len(ascii)-4 <= punycodeDecodeMaxInput {
			if decoded, ok := punycodeDecode(ascii[4:], true); ok {
				if !p.afterPunycode(decoded, denyDot) || !p.checkLabel(start, true, true) {
					return false
				}
			} else {
				if p.fail(nil) {
					return false
				}
				p.buf = append(p.buf, utf8.RuneError)
				for i := 1; i < len(ascii); i++ {
					p.buf = append(p.buf, denyMixedCase(ascii[i], p.deny))
				}
			}
			p.labels = append(p.labels, asciiLabel{labelMixedCasePunycode, label})
			return true
		} else if p.failFast {
			return false
		}
	}
	for i := 0; i < len(ascii); i++ {
		c := denyMixedCase(ascii[i], p.deny)
		if c == utf8.RuneError && p.fail(nil) {
			return false
		}
		p.buf = append(p.buf, c)
	}
	if plain {
		if p.hyphens != hyphensAllow && !p.checkHyphens(p.buf[start:]) {
			return false
		}
		known := asciiLabel{labelMixedCaseASCII, label}
		if p.hadErrors {
			known = asciiLabel{}
		}
		p.labels = append(p.labels, known)
		return true
	}
	p.labels = append(p.labels, asciiLabel{})

	checkMark, checkJoiners := ascii == "", other != ""
	mapped := mapNormalize(other)
	for {
		end := slices.Index(mapped, '.')
		more := end >= 0
		if !more {
			end = len(mapped)
		}
		for _, c := range mapped[:end] {
			c = denyLowerCased(c, p.deny)
			if c == utf8.RuneError && p.fail(nil) {
				return false
			}
			p.buf = append(p.buf, c)
		}
		if l := p.buf[start:]; len(l) >= 4 && l[0] == 'x' && l[1] == 'n' && l[2] == '-' && l[3] == '-' {
			bad := false
			for i := 4; i < len(l); i++ {
				if l[i] >= utf8.RuneSelf {
					if p.fail(&l[i]) {
						return false
					}
					bad = true
				}
			}
			if last := &l[len(l)-1]; *last == '-' {
				// Nothing after the prefix, or no digits after the last delimiter, which would decode to ASCII only.
				if p.fail(last) {
					return false
				}
				bad = true
			}
			if len(l)-4 > punycodeDecodeMaxInput {
				if p.fail(&l[4+punycodeDecodeMaxInput]) {
					return false
				}
				bad = true
			}
			if bad {
				checkMark, checkJoiners = false, false
			} else if decoded, ok := punycodeDecode(string(l[4:]), true); ok {
				checkMark, checkJoiners = true, true
				p.buf = p.buf[:start]
				if !p.afterPunycode(decoded, denyDot) {
					return false
				}
			} else {
				if p.fail(&l[0]) {
					return false
				}
				checkMark, checkJoiners = false, false
			}
		}
		if !p.checkLabel(start, checkMark, checkJoiners) {
			return false
		}
		if !more {
			return true
		}
		mapped = mapped[end+1:]
		p.buf = append(p.buf, '.')
		start = len(p.buf)
		checkMark, checkJoiners = true, true
		p.labels = append(p.labels, asciiLabel{})
	}
}

// afterPunycode appends a decoded label, which has to be valid and normalized as it is.
func (p *processor) afterPunycode(decoded []rune, denyDot *asciiDenyList) bool {
	normalized := normalizeValidate(decoded)
	for i, c := range normalized {
		if c = denyLowerCased(c, denyDot); c == utf8.RuneError {
			normalized[i] = c
			if p.fail(nil) {
				return false
			}
		}
	}
	for i := 0; i < len(normalized) && i < len(decoded); i++ {
		if normalized[i] != decoded[i] {
			if p.fail(&normalized[i]) {
				return false
			}
			break
		}
	}
	p.buf = append(p.buf, normalized...)
	return true
}

func (p *processor) checkHyphens(label []rune) bool {
	if len(label) == 0 {
		return true
	}
	if label[0] == '-' && p.fail(&label[0]) {
		return false
	}
	if last := len(label) - 1; label[last] == '-' && p.fail(&label[last]) {
		return false
	}
	if p.hyphens == hyphensCheck && len(label) >= 4 && label[2] == '-' && label[3] == '-' {
		label[2] = utf8.RuneError
		return !p.fail(&label[3])
	}
	return true
}

func (p *processor) checkLabel(start int, checkMark, checkJoiners bool) bool {
	label := p.buf[start:]
	if p.hyphens != hyphensAllow && !p.checkHyphens(label) {
		return false
	}
	if checkMark && len(label) > 0 && propsOf(label[0]).isMark() && p.fail(&label[0]) {
		return false
	}
	if checkJoiners {
		// The rules ContextJ of RFC 5892
		for i, c := range label {
			if c != 0x200C && c != 0x200D {
				continue
			}
			if i > 0 && propsOf(label[i-1]).combining() == 9 { // a virama
				continue
			}
			// U+200D has only the virama rule.
			if i > 0 && c == 0x200C && joinsBefore(label[:i]) && joinsAfter(label[i+1:]) {
				continue
			}
			if p.fail(&label[i]) {
				return false
			}
		}
	}
	if !isASCIIRunes(label) && len(label) > punycodeEncodeMaxInput && p.fail(&label[punycodeEncodeMaxInput]) {
		return false
	}
	return true
}

func joinsBefore(head []rune) bool {
	for i := len(head) - 1; i >= 0; i-- {
		if t := propsOf(head[i]).joining(); t != joinTransparent {
			return t == joinLeft || t == joinDual
		}
	}
	return false
}

func joinsAfter(tail []rune) bool {
	for _, c := range tail {
		if t := propsOf(c).joining(); t != joinTransparent {
			return t == joinRight || t == joinDual
		}
	}
	return false
}

func isBidiDomain(buf []rune) bool {
	for _, c := range buf {
		if c < 0x590 || 0x900 <= c && c <= 0xFB1C || 0x1F000 <= c && c <= 0x3FFFF || 0xFF00 <= c && c <= 0x107FF || 0x11000 <= c && c <= 0x1E7FF {
			continue // no right-to-left characters there
		}
		if b := propsOf(c).bidi(); b == bidiR || b == bidiAL || b == bidiAN {
			return true
		}
	}
	return false
}

const (
	bidiLastLTR   = 1<<bidiL | 1<<bidiEN
	bidiLastRTL   = 1<<bidiR | 1<<bidiAL | 1<<bidiEN | 1<<bidiAN
	bidiMiddle    = 1<<bidiEN | 1<<bidiES | 1<<bidiCS | 1<<bidiET | 1<<bidiON | 1<<bidiBN | 1<<bidiNSM
	bidiMiddleLTR = 1<<bidiL | bidiMiddle
	bidiMiddleRTL = 1<<bidiR | 1<<bidiAL | 1<<bidiAN | bidiMiddle
)

// checkBidi checks the rules of RFC 5893, section 2, on all labels.
func (p *processor) checkBidi() bool {
	for rest, more := p.buf, true; more; {
		var label []rune
		label, rest, more = cutLabel(rest)
		if len(label) == 0 {
			continue
		}
		first := propsOf(label[0]).bidi()
		if first != bidiL && first != bidiR && first != bidiAL {
			if p.fail(&label[0]) {
				return false
			}
			continue
		}
		middle := label[1:]
		var lastClass bidiClass
		for len(middle) > 0 {
			if lastClass = propsOf(middle[len(middle)-1]).bidi(); lastClass != bidiNSM {
				break
			}
			middle = middle[:len(middle)-1]
		}
		if len(middle) == 0 {
			continue
		}
		last := &middle[len(middle)-1]
		middle = middle[:len(middle)-1]
		allowedLast, allowed := bidiLastRTL, bidiMiddleRTL
		if first == bidiL {
			allowedLast, allowed = bidiLastLTR, bidiMiddleLTR
		}
		if allowedLast&(1<<lastClass) == 0 && p.fail(last) {
			return false
		}
		var numerals bidiClass // the kind of the digits of a right-to-left label: only one is allowed
		for i, c := range middle {
			class := propsOf(c).bidi()
			if allowed&(1<<class) == 0 {
				if p.fail(&middle[i]) {
					return false
				}
			} else if first != bidiL && (class == bidiEN || class == bidiAN) {
				if numerals == 0 {
					numerals = class
				} else if numerals != class && p.fail(&middle[i]) {
					return false
				}
			}
		}
		if (numerals == bidiEN && lastClass == bidiAN || numerals == bidiAN && lastClass == bidiEN) && p.fail(last) {
			return false
		}
	}
	return true
}

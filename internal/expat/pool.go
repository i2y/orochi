// Go translation of xmlparse.c's STRING_POOL operations. Finished strings are
// immutable copies; active bytes are the bytes between C's start and ptr.

package expat

type stringPool struct {
	active []byte
	parser *Parser
}

func (p *stringPool) init(parser *Parser) {
	p.active = nil
	p.parser = parser
}

func (p *stringPool) noteGrowth(add int) bool {
	// Go's slices do not expose allocation failure. Account the same order of
	// logical allocation as expat so the allocation-amplification limiter keeps
	// its externally visible behavior.
	if p.parser != nil && add > 0 && !p.parser.trackAlloc(add) {
		return false
	}
	return true
}

func (p *stringPool) appendChar(c byte) bool {
	if len(p.active) == cap(p.active) {
		n := 2 * cap(p.active)
		if n < 1024 {
			n = 1024
		}
		if !p.noteGrowth(n - cap(p.active)) {
			return false
		}
		old := p.active
		na := make([]byte, len(old), n)
		copy(na, old)
		p.active = na
	}
	p.active = append(p.active, c)
	return true
}

func (p *stringPool) appendBytes(b []byte) bool {
	for _, c := range b {
		if !p.appendChar(c) {
			return false
		}
	}
	return true
}

func (p *stringPool) appendString(s xmlString) bool {
	return s != nil && p.appendBytes([]byte(s)) || s == nil && true
}

func (p *stringPool) append(enc *encoding, data []byte, ptr, end int) bool {
	for ptr < end {
		// Convert through a temporary buffer; expat converts directly into the
		// pool, but only the resulting bytes are observable.
		var buf [256]byte
		from, to, res := enc.utf8Convert(data, ptr, end, buf[:], 0)
		if to > 0 && !p.appendBytes(buf[:to]) {
			return false
		}
		ptr = from
		if res == XML_CONVERT_COMPLETED || res == XML_CONVERT_INPUT_INCOMPLETE {
			break
		}
	}
	return true
}

func (p *stringPool) length() int { return len(p.active) }

func (p *stringPool) lastChar() byte { return p.active[len(p.active)-1] }

func (p *stringPool) chop() { p.active = p.active[:len(p.active)-1] }

func (p *stringPool) discard() { p.active = p.active[:0] }

func (p *stringPool) start() xmlString {
	out := make(xmlString, len(p.active))
	copy(out, p.active)
	if out == nil {
		out = xmlString{}
	}
	return out
}

func (p *stringPool) finish() xmlString {
	out := p.start()
	p.active = p.active[:0]
	return out
}

func (p *stringPool) copyString(s xmlString) xmlString {
	if s == nil {
		return nil
	}
	if !p.appendBytes(s) {
		return nil
	}
	return p.finish()
}

func (p *stringPool) copyStringNoFinish(s xmlString) xmlString {
	if s == nil {
		return nil
	}
	if !p.appendBytes(s) {
		p.discard()
		return nil
	}
	return p.start()
}

func (p *stringPool) copyStringN(s []byte, n int) []byte {
	if n > len(s) {
		n = len(s)
	}
	if !p.appendBytes(s[:n]) {
		return nil
	}
	out := p.finish()
	return []byte(out)
}

func (p *stringPool) storeString(enc *encoding, data []byte, ptr, end int) xmlString {
	before := len(p.active)
	if !p.append(enc, data, ptr, end) {
		p.active = p.active[:before]
		return nil
	}
	return p.finish()
}

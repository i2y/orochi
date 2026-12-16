// Go translation of xmlparse.c's STRING_POOL operations. Finished strings are
// immutable copies; active bytes are the bytes between C's start and ptr.

// The notice of Modules/expat/xmlparse.c:
//                             __  __            _
//                          ___\ \/ /_ __   __ _| |_
//                         / _ \\  /| '_ \ / _` | __|
//                        |  __//  \| |_) | (_| | |_
//                         \___/_/\_\ .__/ \__,_|\__|
//                                  |_| XML parser
//
//    Copyright (c) 1997-2000 Thai Open Source Software Center Ltd
//    Copyright (c) 2000      Clark Cooper <coopercc@users.sourceforge.net>
//    Copyright (c) 2000-2006 Fred L. Drake, Jr. <fdrake@users.sourceforge.net>
//    Copyright (c) 2001-2002 Greg Stein <gstein@users.sourceforge.net>
//    Copyright (c) 2002-2016 Karl Waclawek <karl@waclawek.net>
//    Copyright (c) 2005-2009 Steven Solie <steven@solie.ca>
//    Copyright (c) 2016      Eric Rahm <erahm@mozilla.com>
//    Copyright (c) 2016-2026 Sebastian Pipping <sebastian@pipping.org>
//    Copyright (c) 2016      Gaurav <g.gupta@samsung.com>
//    Copyright (c) 2016      Thomas Beutlich <tc@tbeu.de>
//    Copyright (c) 2016      Gustavo Grieco <gustavo.grieco@imag.fr>
//    Copyright (c) 2016      Pascal Cuoq <cuoq@trust-in-soft.com>
//    Copyright (c) 2016      Ed Schouten <ed@nuxi.nl>
//    Copyright (c) 2017-2022 Rhodri James <rhodri@wildebeest.org.uk>
//    Copyright (c) 2017      Václav Slavík <vaclav@slavik.io>
//    Copyright (c) 2017      Viktor Szakats <commit@vsz.me>
//    Copyright (c) 2017      Chanho Park <chanho61.park@samsung.com>
//    Copyright (c) 2017      Rolf Eike Beer <eike@sf-mail.de>
//    Copyright (c) 2017      Hans Wennborg <hans@chromium.org>
//    Copyright (c) 2018      Anton Maklakov <antmak.pub@gmail.com>
//    Copyright (c) 2018      Benjamin Peterson <benjamin@python.org>
//    Copyright (c) 2018      Marco Maggi <marco.maggi-ipsu@poste.it>
//    Copyright (c) 2018      Mariusz Zaborski <oshogbo@vexillium.org>
//    Copyright (c) 2019      David Loffredo <loffredo@steptools.com>
//    Copyright (c) 2019-2020 Ben Wagner <bungeman@chromium.org>
//    Copyright (c) 2019      Vadim Zeitlin <vadim@zeitlins.org>
//    Copyright (c) 2021      Donghee Na <donghee.na@python.org>
//    Copyright (c) 2022      Samanta Navarro <ferivoz@riseup.net>
//    Copyright (c) 2022      Jeffrey Walton <noloader@gmail.com>
//    Copyright (c) 2022      Jann Horn <jannh@google.com>
//    Copyright (c) 2022      Sean McBride <sean@rogue-research.com>
//    Copyright (c) 2023      Owain Davies <owaind@bath.edu>
//    Copyright (c) 2023-2024 Sony Corporation / Snild Dolkow <snild@sony.com>
//    Copyright (c) 2024-2025 Berkay Eren Ürün <berkay.ueruen@siemens.com>
//    Copyright (c) 2024      Hanno Böck <hanno@gentoo.org>
//    Copyright (c) 2025-2026 Matthew Fernandez <matthew.fernandez@gmail.com>
//    Copyright (c) 2025      Atrem Borovik <polzovatellllk@gmail.com>
//    Copyright (c) 2025      Alfonso Gregory <gfunni234@gmail.com>
//    Copyright (c) 2026      Rosen Penev <rosenp@gmail.com>
//    Copyright (c) 2026      Francesco Bertolaccini
//    Copyright (c) 2026      Christian Ng <christianrng@berkeley.edu>
//    Licensed under the MIT license:
//
//    Permission is  hereby granted,  free of charge,  to any  person obtaining
//    a  copy  of  this  software   and  associated  documentation  files  (the
//    "Software"),  to  deal in  the  Software  without restriction,  including
//    without  limitation the  rights  to use,  copy,  modify, merge,  publish,
//    distribute, sublicense, and/or sell copies of the Software, and to permit
//    persons  to whom  the Software  is  furnished to  do so,  subject to  the
//    following conditions:
//
//    The above copyright  notice and this permission notice  shall be included
//    in all copies or substantial portions of the Software.
//
//    THE  SOFTWARE  IS  PROVIDED  "AS  IS",  WITHOUT  WARRANTY  OF  ANY  KIND,
//    EXPRESS  OR IMPLIED,  INCLUDING  BUT  NOT LIMITED  TO  THE WARRANTIES  OF
//    MERCHANTABILITY, FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN
//    NO EVENT SHALL THE AUTHORS OR  COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM,
//    DAMAGES OR  OTHER LIABILITY, WHETHER  IN AN  ACTION OF CONTRACT,  TORT OR
//    OTHERWISE, ARISING FROM, OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE
//    USE OR OTHER DEALINGS IN THE SOFTWARE.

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

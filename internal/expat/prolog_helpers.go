// Supporting helpers for doProlog: entity table lookup, public-id validation
// and IGNORE-section processing.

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

// lookupEntity is expat's lookup(parser, table, name, sizeof(ENTITY)):
// it finds the entry or inserts a fresh zero-valued one.
func lookupEntity(p *Parser, table *map[string]*entity, name xmlString, create bool) *entity {
	key := xkey(name)
	if e := (*table)[key]; e != nil {
		return e
	}
	if !create {
		return nil
	}
	if !p.dtd.owner.trackAlloc(entityAllocSize + mallocHeader) {
		return nil
	}
	e := &entity{name: xdup(name)}
	(*table)[key] = e
	return e
}

func xmlTokenRole(state *prologState, tok int, enc *encoding, data []byte, ptr, end int) int {
	return state.tokenRole(tok, data, ptr, end, enc)
}

// xmlIsPublicID is XmlIsPublicId: validate a public identifier literal
// (including its surrounding quotes). On failure it also returns the
// position of the offending character, which C stores in *badPtr.
func xmlIsPublicID(enc *encoding, data []byte, ptr, end int) (bool, int) {
	return isPublicID(enc, data, ptr, end)
}

func xmlPredefinedEntityName(enc *encoding, data []byte, ptr, end int) bool {
	return predefinedEntityName(enc, data, ptr, end) != 0
}

// doIgnoreSection mirrors xmlparse.c's doIgnoreSection. It reports whether
// the section was closed in this input; if not, processing must resume in
// ignoreSectionProcessor when more input arrives.
func doIgnoreSection(p *Parser, enc *encoding, data []byte, s, end int, haveMore bool) (XMLError, int, bool) {
	next := s // in case of XML_TOK_NONE or XML_TOK_PARTIAL
	useInternalEvents := enc != p.encoding
	setEvent := func(pos int) {
		if useInternalEvents {
			p.openInternalEntities.internalEventPtr = pos
		} else {
			p.eventPtr = pos
		}
	}
	setEventEnd := func(pos int) {
		if useInternalEvents {
			p.openInternalEntities.internalEventEndPtr = pos
		} else {
			p.eventEndPtr = pos
		}
	}
	setEvent(s)
	tok, tokNext := xmlTok(enc, XML_IGNORE_SECTION_STATE, data, s, end)
	if tokNext >= 0 {
		next = tokNext
	}
	if !accountingDiffTolerated(p, tok, next-s, XML_ACCOUNT_DIRECT) {
		return XML_ERROR_AMPLIFICATION_LIMIT_BREACH, next, false
	}
	setEventEnd(next)
	switch tok {
	case XML_TOK_IGNORE_SECT:
		if p.defaultHandler != nil {
			p.reportDefault(enc, data, s, next)
		}
		p.setErrorEndPtr(enc, next)
		if p.parsingStatus.parsing == XML_FINISHED {
			return XML_ERROR_ABORTED, next, true
		}
		return XML_ERROR_NONE, next, true
	case XML_TOK_INVALID:
		setEvent(next)
		return XML_ERROR_INVALID_TOKEN, next, false
	case XML_TOK_PARTIAL_CHAR:
		if haveMore {
			return XML_ERROR_NONE, s, false
		}
		return XML_ERROR_PARTIAL_CHAR, next, false
	case XML_TOK_PARTIAL, XML_TOK_NONE:
		if haveMore {
			return XML_ERROR_NONE, s, false
		}
		return XML_ERROR_SYNTAX, next, false // XML_ERROR_UNCLOSED_IGNORE_SECTION
	default:
		setEvent(next)
		return XML_ERROR_UNEXPECTED_STATE, next, false
	}
}

func ignoreSectionProcessor(p *Parser, data []byte, start, end int) (int, XMLError) {
	result, next, done := doIgnoreSection(p, p.encoding, data, start, end, !p.parsingStatus.finalBuffer)
	if result != XML_ERROR_NONE {
		return next, result
	}
	if done {
		p.processor = prologProcessor
		return prologProcessor(p, data, next, end)
	}
	return next, result
}

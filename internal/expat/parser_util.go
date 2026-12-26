// Small helpers translated from xmlparse.c: accounting, reporting and entity
// expansion bookkeeping. See COPYING.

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

func entityTrackingOnOpen(p *Parser, e *entity) {
	root := p.root()
	root.entityStats.countEverOpened++
	root.entityStats.currentDepth++
	if root.entityStats.currentDepth > root.entityStats.maximumDepthSeen {
		root.entityStats.maximumDepthSeen++
	}
}

func entityTrackingOnClose(p *Parser, e *entity) {
	root := p.root()
	if root.entityStats.currentDepth > 0 {
		root.entityStats.currentDepth--
	}
}

func accountingGetCurrentAmplification(root *Parser, extraIndirectBytes uint64) float32 {
	const lenOfShortestInclude = float32(len("<!ENTITY a SYSTEM 'b'>"))
	// Add as floats: u64 counts (max ~1.8e19) are far below FLT_MAX, so the
	// sum is always finite and cannot wrap the way an unsigned integer add
	// could.
	indirect := float32(root.accounting.countBytesIndirect) + float32(extraIndirectBytes)
	direct := float32(root.accounting.countBytesDirect)
	if root.accounting.countBytesDirect != 0 {
		return (direct + indirect) / direct
	}
	return (lenOfShortestInclude + indirect) / lenOfShortestInclude
}

func accountingCurrentAmplificationTolerated(root *Parser, extraIndirectBytes uint64) bool {
	countBytesOutput := root.accounting.countBytesDirect + root.accounting.countBytesIndirect
	// Overflow check: extraIndirectBytes can be the maximum, which would
	// otherwise wrap the unsigned total around to a small value and wrongly
	// report the output as tolerated.
	countBytesOutputWithExtra := countBytesOutput + extraIndirectBytes
	if extraIndirectBytes > ^uint64(0)-countBytesOutput {
		countBytesOutputWithExtra = ^uint64(0)
	}
	// orochi: C computes the amplification factor before the comparison with
	// the threshold; it has no side effect, so it is computed only when the
	// threshold is reached (the common case for a document is below it).
	if countBytesOutputWithExtra < root.accounting.activationThresholdBytes {
		return true
	}
	return accountingGetCurrentAmplification(root, extraIndirectBytes) <= root.accounting.maximumAmplificationFactor
}

func accountingDiffTolerated(p *Parser, tok int, bytesMore int, account xmlAccount) bool {
	switch tok {
	case XML_TOK_INVALID, XML_TOK_PARTIAL, XML_TOK_PARTIAL_CHAR, XML_TOK_NONE:
		return true
	}
	if account == XML_ACCOUNT_NONE {
		return true
	}
	root := p.root()
	isDirect := account == XML_ACCOUNT_DIRECT && p == root
	target := &root.accounting.countBytesIndirect
	if isDirect {
		target = &root.accounting.countBytesDirect
	}
	if *target > ^uint64(0)-uint64(bytesMore) {
		return false
	}
	*target += uint64(bytesMore)
	// orochi: the first test of accountingCurrentAmplificationTolerated(root,
	// 0), here because this runs for every token and that function is too big
	// to be inlined; below the activation threshold nothing else is computed,
	// except once in interruptBytes.
	total := root.accounting.countBytesDirect + root.accounting.countBytesIndirect
	if total < root.accounting.lookAt {
		return true
	}
	if total >= root.accounting.interruptAt {
		root.accounting.interruptAt = total + interruptBytes
		root.accounting.setLookAt()
		if p.interrupted() {
			return false
		}
	}
	return accountingCurrentAmplificationTolerated(root, 0)
}

// interruptBytes is how many bytes of tokens, those of the expanded entities
// too, and interruptWork how many units of other work (addWork) a parse does
// between two calls of the interrupt handler.
const (
	interruptBytes = 1 << 16
	interruptWork  = 1 << 16
)

// interrupted calls the interrupt handler, as a handler; true ends the parse.
func (p *Parser) interrupted() bool {
	h := p.root().interruptHandler
	if h == nil {
		return false
	}
	p.beforeHandler()
	end := h()
	p.afterHandler()
	return end
}

// addWork counts n units of work, each about that of an attribute, that one
// short token can ask for, such as the default attributes of an element. It
// returns true when the parse has to end.
func (p *Parser) addWork(n int) bool {
	root := p.root()
	if root.accounting.work += n; root.accounting.work < interruptWork {
		return false
	}
	root.accounting.work = 0
	return p.interrupted()
}

func (p *Parser) eventIsMain(enc *encoding) bool { return enc == p.encoding }

func (p *Parser) setEvent(enc *encoding, ptr, endPtr int) {
	if p.eventIsMain(enc) {
		p.eventPtr = ptr
		p.eventEndPtr = endPtr
		return
	}
	if e := p.openInternalEntities; e != nil {
		e.internalEventPtr = ptr
		e.internalEventEndPtr = endPtr
		e.hasInternalEvent = true
	}
}

func (p *Parser) setEventPtr(enc *encoding, ptr int) {
	if p.eventIsMain(enc) {
		p.eventPtr = ptr
		return
	}
	if e := p.openInternalEntities; e != nil {
		e.internalEventPtr = ptr
		e.hasInternalEvent = true
	}
}

func (p *Parser) setEventEndPtr(enc *encoding, ptr int) {
	if p.eventIsMain(enc) {
		p.eventEndPtr = ptr
		return
	}
	if e := p.openInternalEntities; e != nil {
		e.internalEventEndPtr = ptr
		e.hasInternalEvent = true
	}
}

func normalizeLines(s []byte) {
	// C rewrites in place: turn CR LF and CR into LF.
	w := 0
	for r := 0; r < len(s); r++ {
		if s[r] == 0x0d {
			s[w] = 0x0a
			w++
			if r+1 < len(s) && s[r+1] == 0x0a {
				r++
			}
		} else {
			s[w] = s[r]
			w++
		}
	}
	// The C original uses NUL termination and therefore effectively truncates.
	// Callers in this port need the shortened length, so encode it by resizing
	// in place when possible. This helper is only used immediately before a
	// callback; callbacks receive normalizeLinesResult.
}

func normalizeLinesResult(s xmlString) xmlString {
	w := 0
	b := []byte(s)
	for r := 0; r < len(b); r++ {
		if b[r] == 0x0d {
			b[w] = 0x0a
			w++
			if r+1 < len(b) && b[r+1] == 0x0a {
				r++
			}
		} else {
			b[w] = b[r]
			w++
		}
	}
	return xmlString(b[:w])
}

func (p *Parser) reportProcessingInstruction(enc *encoding, data []byte, start, end int) bool {
	if p.processingInstructionHandler == nil {
		if p.defaultHandler != nil {
			p.reportDefault(enc, data, start, end)
		}
		return true
	}
	start += enc.minBytesPerChar * 2
	tem := start + nameLength(enc, data, start)
	target := p.tempPool.storeString(enc, data, start, tem)
	if target == nil {
		return false
	}
	d := p.tempPool.storeString(enc, data, skipS(enc, data, tem), end-enc.minBytesPerChar*2)
	if d == nil {
		return false
	}
	d = normalizeLinesResult(d)
	p.beforeHandler()
	p.processingInstructionHandler(p.handlerArg, target, d)
	p.afterHandler()
	p.tempPool.clear()
	return true
}

func (p *Parser) reportComment(enc *encoding, data []byte, start, end int) bool {
	if p.commentHandler == nil {
		if p.defaultHandler != nil {
			p.reportDefault(enc, data, start, end)
		}
		return true
	}
	d := p.tempPool.storeString(enc, data, start+enc.minBytesPerChar*4, end-enc.minBytesPerChar*3)
	if d == nil {
		return false
	}
	d = normalizeLinesResult(d)
	p.beforeHandler()
	p.commentHandler(p.handlerArg, d)
	p.afterHandler()
	p.tempPool.clear()
	return true
}

func (p *Parser) reportDefault(enc *encoding, data []byte, start, end int) {
	if p.defaultHandler == nil {
		return
	}
	if !enc.isUtf8 {
		// C's do-while: the handler is called at least once, and the
		// event's start moves to the end of what it was given even after
		// the last piece, unlike the character data handler's loops. The
		// loop ends early when the handler removes itself.
		for {
			from, to, res := enc.utf8Convert(data, start, end, p.dataBuf, 0)
			p.setEventEndPtr(enc, from)
			p.callDefaultHandler(p.dataBuf[:to])
			start = from
			p.setEventPtr(enc, start)
			if p.defaultHandler == nil || res == XML_CONVERT_COMPLETED || res == XML_CONVERT_INPUT_INCOMPLETE {
				break
			}
		}
	} else {
		p.callDefaultHandler(data[start:end])
	}
}

// callDefaultHandler is callDefaultHandler. C splits the text into pieces of
// at most INT_MAX characters; the length argument of the Go handler is the
// slice length, so no splitting is needed. The handler may have been removed
// by an earlier callback.
func (p *Parser) callDefaultHandler(s []byte) {
	p.beforeHandler()
	if p.defaultHandler != nil {
		p.defaultHandler(p.handlerArg, s)
	}
	p.afterHandler()
}

// reportCharacterData is reportCharacterData (see callDefaultHandler on the
// INT_MAX splitting).
func (p *Parser) reportCharacterData(s []byte) {
	p.beforeHandler()
	if p.characterDataHandler != nil {
		p.characterDataHandler(p.handlerArg, s)
	}
	p.afterHandler()
}

// beforeHandler and afterHandler bracket every call of an application
// handler, as in C, so that the public entry points that must not run from
// inside a handler can tell.
func (p *Parser) beforeHandler() { p.handlerCallDepth++ }

func (p *Parser) afterHandler() { p.handlerCallDepth-- }

func (p *Parser) isCalledFromInsideHandler() bool { return p.handlerCallDepth > 0 }

func processEntity(p *Parser, ent *entity, betweenDecl bool, typ entityType) XMLError {
	var openEntityList **openInternalEntity
	var freeEntityList **openInternalEntity
	switch typ {
	case entityInternal:
		p.processor = internalEntityProcessor
		openEntityList = &p.openInternalEntities
		freeEntityList = &p.freeInternalEntities
	case entityAttribute:
		openEntityList = &p.openAttributeEntities
		freeEntityList = &p.freeAttributeEntities
	case entityValue:
		openEntityList = &p.openValueEntities
		freeEntityList = &p.freeValueEntities
	default:
		return XML_ERROR_UNEXPECTED_STATE
	}
	// Compute entity size assuming immediate access.
	if ent.textLen > 0 && ent.expandedSize == 0 {
		table := p.dtd.generalEntities
		if ent.isParam {
			table = p.dtd.paramEntities
		}
		if result := resolveEntityClosureExpandedSize(p, table, ent); result != XML_ERROR_NONE {
			return result
		}
	}

	// Reject an amplification attack before acquiring openEntity, so a
	// rejected entity leaks nothing and leaves entity state untouched.
	if ent.expandedSize > 0 {
		// Overflow of expandedSize aborts parsing during resolution (on first
		// expansion), so the stored value here is always exact.
		if !accountingCurrentAmplificationTolerated(p.root(), ent.expandedSize) {
			return XML_ERROR_AMPLIFICATION_LIMIT_BREACH
		}
	}

	var openEntity *openInternalEntity
	if *freeEntityList != nil {
		openEntity = *freeEntityList
		*freeEntityList = openEntity.next
	} else {
		openEntity = &openInternalEntity{}
	}
	ent.open = true
	ent.hasMore = true
	entityTrackingOnOpen(p, ent)
	ent.processed = 0
	openEntity.next = *openEntityList
	*openEntityList = openEntity
	openEntity.entity = ent
	openEntity.typ = typ
	openEntity.startTagLevel = p.tagLevel
	openEntity.betweenDecl = betweenDecl
	openEntity.internalEventPtr = 0
	openEntity.internalEventEndPtr = 0
	openEntity.hasInternalEvent = false
	if typ == entityInternal {
		p.reenter = true
	}
	return XML_ERROR_NONE
}

// callExternalEntityRefHandler calls the external entity reference handler
// as a handler (see beforeHandler); it returns the handler's status.
func (p *Parser) callExternalEntityRefHandler(context, base, systemID, publicID xmlString) int {
	outer := p.entityParsers
	p.entityParsers = nil
	p.inEntityRefHandler++
	p.beforeHandler()
	status := p.externalEntityRefHandler(p.externalEntityRefHandlerArg, context, base, systemID, publicID)
	p.afterHandler()
	p.inEntityRefHandler--
	for _, parser := range p.entityParsers {
		parser.releaseAllocs()
	}
	p.entityParsers = outer
	return status
}

// callNotStandaloneHandler calls the not standalone handler as a handler.
func (p *Parser) callNotStandaloneHandler() int {
	p.beforeHandler()
	status := p.notStandaloneHandler(p.handlerArg)
	p.afterHandler()
	return status
}

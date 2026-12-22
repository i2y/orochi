// Go translation of xmlparse.c's DTD declaration helpers, entity-value
// expansion, namespace context serialization and content-model construction.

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

const contextSep = byte(0x0c)
const initScaffoldElements = 32

func normalizePublicID(publicID xmlString) xmlString {
	out := make([]byte, 0, len(publicID))
	for _, c := range publicID {
		switch c {
		case 0x20, 0x0d, 0x0a:
			if len(out) != 0 && out[len(out)-1] != 0x20 {
				out = append(out, 0x20)
			}
		default:
			out = append(out, c)
		}
	}
	if len(out) != 0 && out[len(out)-1] == 0x20 {
		out = out[:len(out)-1]
	}
	return xmlString(out)
}

func defineAttribute(typ *elementType, attID *attributeID, isCdata, isID bool, value xmlString, p *Parser) bool {
	if value != nil || isID {
		if _, found := typ.defaultAttsMap[xkey(attID.name)]; found {
			return true
		}
		if isID && typ.idAtt == nil && !attID.xmlns {
			typ.idAtt = attID
		}
	}
	if !p.dtd.owner.trackAlloc(32) {
		return false
	}
	typ.defaultAtts = append(typ.defaultAtts, defaultAttribute{id: attID, value: value, isCdata: isCdata})
	if !isCdata {
		attID.maybeTokenized = true
	}
	// The XML 1.0r4 spec says: "When more than one definition is provided for
	// the same attribute of a given element type, the first declaration is
	// binding and later declarations are ignored."
	if _, initialized := typ.defaultAttsMap[xkey(attID.name)]; !initialized {
		typ.defaultAttsMap[xkey(attID.name)] = typ.nDefaultAtts
	}
	typ.nDefaultAtts++
	return true
}

func getElementType(p *Parser, enc *encoding, data []byte, ptr, end int) *elementType {
	name := p.dtd.pool.storeString(enc, data, ptr, end)
	if name == nil {
		return nil
	}
	key := xkey(name)
	ret := p.dtd.elementTypes[key]
	if ret == nil {
		if !p.dtd.owner.trackAlloc(elementTypeAllocSize + mallocHeader) {
			return nil
		}
		ret = newElementType(xdup(name))
		p.dtd.elementTypes[key] = ret
		if p.ns && !setElementTypePrefix(p, ret) {
			return nil
		}
	} else {
		p.dtd.pool.undoFinish()
	}
	return ret
}

func (p *Parser) storeEntityValue(enc *encoding, data []byte, entityTextPtr, entityTextEnd int, account xmlAccount) (int, XMLError) {
	dtd := p.dtd
	pool := &dtd.entityValuePool
	result := XML_ERROR_NONE
	oldInEntityValue := p.prologState.inEntityValue
	p.prologState.inEntityValue = true
	next := entityTextPtr

	endEntityValue := func() (int, XMLError) {
		p.prologState.inEntityValue = oldInEntityValue
		return next, result
	}
	if entityTextPtr >= entityTextEnd {
		return endEntityValue()
	}
	for {
		next = entityTextPtr
		tok, nextTok := xmlLiteralTok(enc, XML_ENTITY_VALUE_LITERAL, data, entityTextPtr, entityTextEnd)
		if nextTok >= 0 {
			next = nextTok
		}
		if !accountingDiffTolerated(p, tok, next-entityTextPtr, account) {
			result = XML_ERROR_AMPLIFICATION_LIMIT_BREACH
			return endEntityValue()
		}
		switch tok {
		case XML_TOK_PARAM_ENTITY_REF:
			if p.isParamEntity || enc != p.encoding {
				name := p.tempPool.storeString(enc, data, entityTextPtr+enc.minBytesPerChar, next-enc.minBytesPerChar)
				if name == nil {
					result = XML_ERROR_NO_MEMORY
					return endEntityValue()
				}
				ent := dtd.paramEntities[xkey(name)]
				p.tempPool.undoFinish()
				if ent == nil {
					dtd.keepProcessing = dtd.standalone
					return endEntityValue()
				}
				if ent.open || ent == p.declEntity {
					if enc == p.encoding {
						p.eventPtr = entityTextPtr
					}
					result = XML_ERROR_RECURSIVE_ENTITY_REF
					return endEntityValue()
				}
				if ent.systemID != nil {
					if p.externalEntityRefHandler != nil {
						dtd.paramEntityRead = false
						ent.open = true
						entityTrackingOnOpen(p, ent)
						if p.callExternalEntityRefHandler(nil, ent.base, ent.systemID, ent.publicID) == 0 {
							entityTrackingOnClose(p, ent)
							ent.open = false
							result = XML_ERROR_EXTERNAL_ENTITY_HANDLING
							return endEntityValue()
						}
						entityTrackingOnClose(p, ent)
						ent.open = false
						if !dtd.paramEntityRead {
							dtd.keepProcessing = dtd.standalone
						}
					} else {
						dtd.keepProcessing = dtd.standalone
					}
				} else {
					result = processEntity(p, ent, false, entityValue)
					return endEntityValue()
				}
				break
			}
			p.eventPtr = entityTextPtr
			result = XML_ERROR_PARAM_ENTITY_REF
			return endEntityValue()
		case XML_TOK_NONE:
			result = XML_ERROR_NONE
			return endEntityValue()
		case XML_TOK_ENTITY_REF, XML_TOK_DATA_CHARS:
			if !pool.append(enc, data, entityTextPtr, next) {
				result = XML_ERROR_NO_MEMORY
				return endEntityValue()
			}
		case XML_TOK_TRAILING_CR:
			next = entityTextPtr + enc.minBytesPerChar
			fallthrough
		case XML_TOK_DATA_NEWLINE:
			if !pool.appendChar(0x0a) {
				result = XML_ERROR_NO_MEMORY
				return endEntityValue()
			}
		case XML_TOK_CHAR_REF:
			n := charRefNumber(enc, data, entityTextPtr)
			if n < 0 {
				if enc == p.encoding {
					p.eventPtr = entityTextPtr
				}
				result = XML_ERROR_BAD_CHAR_REF
				return endEntityValue()
			}
			var buf [4]byte
			ln := xmlUTF8Encode(n, buf[:])
			if !pool.appendBytes(buf[:ln]) {
				result = XML_ERROR_NO_MEMORY
				return endEntityValue()
			}
		case XML_TOK_PARTIAL:
			if enc == p.encoding {
				p.eventPtr = entityTextPtr
			}
			result = XML_ERROR_INVALID_TOKEN
			return endEntityValue()
		case XML_TOK_INVALID:
			if enc == p.encoding {
				p.eventPtr = next
			}
			result = XML_ERROR_INVALID_TOKEN
			return endEntityValue()
		default:
			if enc == p.encoding {
				p.eventPtr = entityTextPtr
			}
			result = XML_ERROR_UNEXPECTED_STATE
			return endEntityValue()
		}
		entityTextPtr = next
	}
}

func (p *Parser) callStoreEntityValue(enc *encoding, data []byte, entityTextPtr, entityTextEnd int, account xmlAccount) XMLError {
	next := entityTextPtr
	result := XML_ERROR_NONE
	for {
		if p.openValueEntities == nil {
			next, result = p.storeEntityValue(enc, data, next, entityTextEnd, account)
		} else {
			openEntity := p.openValueEntities
			ent := openEntity.entity
			textStart := ent.processed
			textEnd := ent.textLen
			nextInEntity := textStart
			if ent.hasMore {
				nextInEntity, result = p.storeEntityValue(p.internalEncoding, ent.textPtr, textStart, textEnd, XML_ACCOUNT_ENTITY_EXPANSION)
				if result != XML_ERROR_NONE {
					break
				}
				if textEnd != nextInEntity {
					ent.processed = nextInEntity
					continue
				}
				ent.hasMore = false
				continue
			}
			entityTrackingOnClose(p, ent)
			ent.open = false
			p.openValueEntities = p.openValueEntities.next
			openEntity.next = p.freeValueEntities
			p.freeValueEntities = openEntity
		}
		if result != XML_ERROR_NONE || (p.openValueEntities == nil && entityTextEnd == next) {
			break
		}
	}
	return result
}

func (p *Parser) getContext() xmlString {
	dtd := p.dtd
	needSep := false
	p.tempPool.discard()
	if dtd.defaultPrefix.binding != nil {
		if !p.tempPool.appendChar('=') {
			return nil
		}
		l := dtd.defaultPrefix.binding.uriLen
		if p.namespaceSeparator != 0 {
			l--
		}
		if !p.tempPool.appendBytes(dtd.defaultPrefix.binding.uri[:l]) {
			return nil
		}
		needSep = true
	}
	// Go map order is not C hash order; neither order is part of expat's API.
	for _, prefix := range dtd.prefixes {
		if prefix.binding == nil {
			continue
		}
		if needSep && !p.tempPool.appendChar(contextSep) {
			return nil
		}
		if !p.tempPool.appendBytes(prefix.name) || !p.tempPool.appendChar('=') {
			return nil
		}
		l := prefix.binding.uriLen
		if p.namespaceSeparator != 0 {
			l--
		}
		if !p.tempPool.appendBytes(prefix.binding.uri[:l]) {
			return nil
		}
		needSep = true
	}
	for _, e := range dtd.generalEntities {
		if !e.open {
			continue
		}
		if needSep && !p.tempPool.appendChar(contextSep) {
			return nil
		}
		if !p.tempPool.appendBytes(e.name) {
			return nil
		}
		needSep = true
	}
	return p.tempPool.start()
}

func (p *Parser) setContext(context xmlString) bool {
	if context == nil {
		return false
	}
	dtd := p.dtd
	p.tempPool.discard()
	for i := 0; i < len(context); {
		// Read one item up to the separator.
		end := i
		for end < len(context) && context[end] != contextSep {
			end++
		}
		item := context[i:end]
		if eq := indexByte(item, '='); eq >= 0 {
			prefix := &dtd.defaultPrefix
			if eq != 0 {
				prefix = lookupPrefix(p, xmlString(item[:eq]))
				if prefix == nil {
					return false
				}
			}
			if p.addBinding(prefix, nil, xmlString(item[eq+1:]), &p.inheritedBindings) != XML_ERROR_NONE {
				return false
			}
		} else if len(item) != 0 {
			if e := dtd.generalEntities[xkey(xmlString(item))]; e != nil {
				e.open = true
			}
		}
		if end == len(context) {
			break
		}
		i = end + 1
	}
	return true
}

func indexByte(b []byte, c byte) int {
	for i, v := range b {
		if v == c {
			return i
		}
	}
	return -1
}

func nextScaffoldPart(p *Parser) int {
	dtd := p.dtd
	if dtd.scaffIndex == nil {
		if p.groupSize == 0 {
			p.groupSize = 32
			p.groupConnector = make([]byte, p.groupSize)
		}
		dtd.scaffIndex = make([]int, p.groupSize)
	}
	if dtd.scaffCount >= dtd.scaffSize {
		if dtd.scaffSize == 0 {
			dtd.scaffSize = initScaffoldElements
		} else {
			dtd.scaffSize *= 2
		}
		ns := make([]contentScaffold, dtd.scaffSize)
		copy(ns, dtd.scaffold)
		dtd.scaffold = ns
	}
	next := int(dtd.scaffCount)
	dtd.scaffCount++
	me := &dtd.scaffold[next]
	if dtd.scaffLevel != 0 {
		parent := &dtd.scaffold[dtd.scaffIndex[dtd.scaffLevel-1]]
		if parent.lastchild != 0 {
			dtd.scaffold[parent.lastchild].nextsib = next
		}
		if parent.childcnt == 0 {
			parent.firstchild = next
		}
		parent.lastchild = next
		parent.childcnt++
	}
	me.firstchild, me.lastchild, me.childcnt, me.nextsib = 0, 0, 0, 0
	return next
}

func buildModel(p *Parser) *XMLContent {
	dtd := p.dtd
	count := int(dtd.scaffCount)
	if count == 0 {
		return nil
	}
	nodes := make([]*XMLContent, count)
	for i := 0; i < count; i++ {
		sc := &dtd.scaffold[i]
		nodes[i] = &XMLContent{Type: sc.typ, Quant: sc.quant}
		if sc.typ == XML_CTYPE_NAME {
			nodes[i].Name = xkey(sc.name)
		}
	}
	for i := 0; i < count; i++ {
		sc := &dtd.scaffold[i]
		if sc.typ == XML_CTYPE_NAME {
			continue
		}
		for cn := sc.firstchild; cn != 0; cn = dtd.scaffold[cn].nextsib {
			nodes[i].Children = append(nodes[i].Children, nodes[cn])
		}
		nodes[i].Numchildren = len(nodes[i].Children)
	}
	return nodes[0]
}

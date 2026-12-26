// Go translation of xmlparse.c's content tokenizer driver, character-data
// reporting, CDATA sections and internal entity processor. See COPYING.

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

import "bytes"

func contentProcessor(p *Parser, data []byte, start, end int) (int, XMLError) {
	startTagLevel := 0
	if p.parentParser != nil {
		startTagLevel = 1
	}
	next, err := doContent(p, startTagLevel, p.encoding, data, start, end, !p.parsingStatus.finalBuffer, XML_ACCOUNT_DIRECT)
	if err == XML_ERROR_NONE {
		if !storeRawNames(p) {
			return next, XML_ERROR_NO_MEMORY
		}
	}
	return next, err
}

func externalEntityContentProcessor(p *Parser, data []byte, start, end int) (int, XMLError) {
	next, err := doContent(p, 1, p.encoding, data, start, end, !p.parsingStatus.finalBuffer, XML_ACCOUNT_ENTITY_EXPANSION)
	if err == XML_ERROR_NONE {
		if !storeRawNames(p) {
			return next, XML_ERROR_NO_MEMORY
		}
	}
	return next, err
}

// storeRawNames is a no-op in the Go translation: raw tag names are copied out
// of the input buffer eagerly when tags are pushed, so there is no deferred
// copy to perform. It is kept as a function to mirror xmlparse.c's structure.
func storeRawNames(p *Parser) bool {
	return true
}

// newline is what the handler of character data gets for the end of a line.
var newline = []byte{0x0a}

func convertUTF8All(enc *encoding, data []byte, start, end int) []byte {
	if enc.kind == encKindUTF8 {
		src := data[start:end]
		return bytes.Clone(src[:trimToCompleteUTF8Characters(src, len(src))])
	}
	out := make([]byte, 0, end-start)
	buf := make([]byte, 256)
	for start < end {
		from, to, res := enc.utf8Convert(data, start, end, buf, 0)
		out = append(out, buf[:to]...)
		start = from
		if res == XML_CONVERT_COMPLETED || res == XML_CONVERT_INPUT_INCOMPLETE {
			break
		}
	}
	return out
}

func predefinedEntityChar(enc *encoding, data []byte, ptr, end int) byte {
	return byte(predefinedEntityName(enc, data, ptr, end))
}

func doContent(p *Parser, startTagLevel int, enc *encoding, data []byte, s, end int, haveMore bool, account xmlAccount) (int, XMLError) {
	dtd := p.dtd
	p.setEvent(enc, s, s)

	for {
		next := s
		tok, nextTok := xmlTok(enc, XML_CONTENT_STATE, data, s, end)
		if nextTok >= 0 {
			next = nextTok
		}
		accountAfter := next
		if tok == XML_TOK_TRAILING_RSQB || tok == XML_TOK_TRAILING_CR {
			if haveMore {
				accountAfter = s
			} else {
				accountAfter = end
			}
		}
		if !accountingDiffTolerated(p, tok, accountAfter-s, account) {
			return next, XML_ERROR_AMPLIFICATION_LIMIT_BREACH
		}
		p.setEventEndPtr(enc, next)
		switch tok {
		case XML_TOK_TRAILING_CR:
			if haveMore {
				return s, XML_ERROR_NONE
			}
			p.setEventEndPtr(enc, end)
			if p.characterDataHandler != nil {
				p.reportCharacterData(newline)
			} else if p.defaultHandler != nil {
				p.reportDefault(enc, data, s, end)
			}
			if startTagLevel == 0 {
				return next, XML_ERROR_NO_ELEMENTS
			}
			if p.tagLevel != startTagLevel {
				return next, XML_ERROR_ASYNC_ENTITY
			}
			return end, XML_ERROR_NONE

		case XML_TOK_NONE:
			if haveMore {
				return s, XML_ERROR_NONE
			}
			if startTagLevel > 0 {
				if p.tagLevel != startTagLevel {
					return s, XML_ERROR_ASYNC_ENTITY
				}
				return s, XML_ERROR_NONE
			}
			return s, XML_ERROR_NO_ELEMENTS
		case XML_TOK_INVALID:
			p.setEventPtr(enc, next)
			return next, XML_ERROR_INVALID_TOKEN
		case XML_TOK_PARTIAL:
			if haveMore {
				return s, XML_ERROR_NONE
			}
			return s, XML_ERROR_UNCLOSED_TOKEN
		case XML_TOK_PARTIAL_CHAR:
			if haveMore {
				return s, XML_ERROR_NONE
			}
			return s, XML_ERROR_PARTIAL_CHAR

		case XML_TOK_ENTITY_REF:
			ch := predefinedEntityChar(enc, data, s+enc.minBytesPerChar, next-enc.minBytesPerChar)
			if ch != 0 {
				// We are replacing 4-6 characters of the input with 1, so there
				// is no amplification: C records it without protection, and
				// ignores the result.
				accountingDiffTolerated(p, tok, 1, XML_ACCOUNT_ENTITY_EXPANSION)
				if p.characterDataHandler != nil {
					p.reportCharacterData([]byte{ch})
				} else if p.defaultHandler != nil {
					p.reportDefault(enc, data, s, next)
				}
				break
			}
			name := p.tempPool.storeString(enc, data, s+enc.minBytesPerChar, next-enc.minBytesPerChar)
			if name == nil {
				return next, XML_ERROR_NO_MEMORY
			}
			ent := dtd.generalEntities[xkey(name)]
			p.tempPool.undoFinish()
			if !dtd.hasParamEntityRefs || dtd.standalone {
				if ent == nil {
					return next, XML_ERROR_UNDEFINED_ENTITY
				} else if !ent.isInternal {
					return next, XML_ERROR_ENTITY_DECLARED_IN_PE
				}
			} else if ent == nil {
				if p.skippedEntityHandler != nil {
					p.beforeHandler()
					p.skippedEntityHandler(p.handlerArg, name, 0)
					p.afterHandler()
				} else if p.defaultHandler != nil {
					p.reportDefault(enc, data, s, next)
				}
				break
			}
			if ent.open {
				return next, XML_ERROR_RECURSIVE_ENTITY_REF
			}
			if ent.notation != nil {
				return next, XML_ERROR_BINARY_ENTITY_REF
			}
			if ent.textPtr != nil {
				if !p.defaultExpandInternalEntities {
					if p.skippedEntityHandler != nil {
						p.beforeHandler()
						p.skippedEntityHandler(p.handlerArg, ent.name, 0)
						p.afterHandler()
					} else if p.defaultHandler != nil {
						p.reportDefault(enc, data, s, next)
					}
					break
				}
				if result := processEntity(p, ent, false, entityInternal); result != XML_ERROR_NONE {
					return next, result
				}
			} else if p.externalEntityRefHandler != nil {
				if len(dtd.prefixes)+len(dtd.generalEntities) > 16 && p.addWork(len(dtd.prefixes)+len(dtd.generalEntities)) {
					return next, XML_ERROR_ABORTED
				}
				ent.open = true
				context := p.getContext()
				ent.open = false
				if context == nil {
					return next, XML_ERROR_NO_MEMORY
				}
				if p.callExternalEntityRefHandler(context, ent.base, ent.systemID, ent.publicID) == 0 {
					return next, XML_ERROR_EXTERNAL_ENTITY_HANDLING
				}
				p.tempPool.discard()
			} else if p.defaultHandler != nil {
				p.reportDefault(enc, data, s, next)
			}

		case XML_TOK_START_TAG_NO_ATTS, XML_TOK_START_TAG_WITH_ATTS:
			var tg *tag
			if p.freeTagList != nil {
				tg = p.freeTagList
				p.freeTagList = p.freeTagList.parent
			} else {
				if !p.trackAlloc(tagAllocSize + initTagBufSize + 2*mallocHeader) {
					return next, XML_ERROR_NO_MEMORY
				}
				tg = &tag{bufSize: initTagBufSize}
			}
			tg.bindings = nil
			tg.parent = p.tagStack
			p.tagStack = tg
			tg.name.localPart = nil
			tg.name.prefix = nil
			rawStart := s + enc.minBytesPerChar
			rawLen := nameLength(enc, data, rawStart)
			tg.rawName = append(tg.rawName[:0], data[rawStart:rawStart+rawLen]...)
			tg.rawNameLength = rawLen
			p.tagLevel++
			for tg.bufSize <= rawLen {
				if !p.trackAlloc(tg.bufSize) {
					return next, XML_ERROR_NO_MEMORY
				}
				tg.bufSize *= 2
			}
			tg.name.str = xmlString(convertUTF8All(enc, data, rawStart, rawStart+rawLen))
			tg.name.strLen = len(tg.name.str)
			result := p.storeAtts(enc, data, s, &tg.name, &tg.bindings, account)
			if result != XML_ERROR_NONE {
				return next, result
			}
			if p.startElementHandler != nil {
				p.beforeHandler()
				p.startElementHandler(p.handlerArg, tg.name.str, p.appAtts)
				p.afterHandler()
			} else if p.defaultHandler != nil {
				p.reportDefault(enc, data, s, next)
			}
			p.tempPool.clear()

		case XML_TOK_EMPTY_ELEMENT_NO_ATTS, XML_TOK_EMPTY_ELEMENT_WITH_ATTS:
			rawName := s + enc.minBytesPerChar
			bindings := (*binding)(nil)
			noElmHandlers := true
			name := tagName{}
			name.str = p.tempPool.storeString(enc, data, rawName, rawName+nameLength(enc, data, rawName))
			if name.str == nil {
				return next, XML_ERROR_NO_MEMORY
			}
			result := p.storeAtts(enc, data, s, &name, &bindings, XML_ACCOUNT_NONE)
			if result != XML_ERROR_NONE {
				p.freeBindings(bindings)
				return next, result
			}
			if p.startElementHandler != nil {
				p.beforeHandler()
				p.startElementHandler(p.handlerArg, name.str, p.appAtts)
				p.afterHandler()
				noElmHandlers = false
			}
			if p.endElementHandler != nil {
				if p.startElementHandler != nil {
					p.setEventPtr(enc, next)
				}
				p.beforeHandler()
				p.endElementHandler(p.handlerArg, name.str)
				p.afterHandler()
				noElmHandlers = false
			}
			if noElmHandlers && p.defaultHandler != nil {
				p.reportDefault(enc, data, s, next)
			}
			p.tempPool.clear()
			p.freeBindings(bindings)
			if p.tagLevel == 0 && p.parsingStatus.parsing != XML_FINISHED {
				if p.parsingStatus.parsing == XML_SUSPENDED || (p.parsingStatus.parsing == XML_PARSING && p.reenter) {
					p.processor = epilogProcessor
				} else {
					return epilogProcessor(p, data, next, end)
				}
			}

		case XML_TOK_END_TAG:
			if p.tagLevel == startTagLevel {
				return next, XML_ERROR_ASYNC_ENTITY
			}
			tg := p.tagStack
			rawName := s + enc.minBytesPerChar*2
			l := nameLength(enc, data, rawName)
			if l != tg.rawNameLength || string(tg.rawName) != string(data[rawName:rawName+l]) {
				p.setEventPtr(enc, rawName)
				return next, XML_ERROR_TAG_MISMATCH
			}
			p.tagStack = tg.parent
			tg.parent = p.freeTagList
			p.freeTagList = tg
			p.tagLevel--
			if p.endElementHandler != nil {
				if p.ns && tg.name.localPart != nil {
					// localPart and prefix may have been overwritten in the
					// namespace URI's buffer, which this name shares with
					// the names of the elements inside.
					uri := append(tg.name.str[:tg.name.uriLen], tg.name.localPart...)
					if p.nsTriplets && p.namespaceSeparator != 0 && tg.name.prefix != nil {
						uri = append(uri, p.namespaceSeparator)
						uri = append(uri, tg.name.prefix...)
					}
					tg.name.str = xmlString(uri)
				}
				p.beforeHandler()
				p.endElementHandler(p.handlerArg, tg.name.str)
				p.afterHandler()
			} else if p.defaultHandler != nil {
				p.reportDefault(enc, data, s, next)
			}
			for tg.bindings != nil {
				b := tg.bindings
				if p.endNamespaceDeclHandler != nil {
					p.beforeHandler()
					p.endNamespaceDeclHandler(p.handlerArg, b.prefix.name)
					p.afterHandler()
				}
				tg.bindings = tg.bindings.nextTagBinding
				b.nextTagBinding = p.freeBindingList
				p.freeBindingList = b
				b.prefix.binding = b.prevPrefixBinding
			}
			if p.tagLevel == 0 && p.parsingStatus.parsing != XML_FINISHED {
				if p.parsingStatus.parsing == XML_SUSPENDED || (p.parsingStatus.parsing == XML_PARSING && p.reenter) {
					p.processor = epilogProcessor
				} else {
					return epilogProcessor(p, data, next, end)
				}
			}

		case XML_TOK_CHAR_REF:
			n := charRefNumber(enc, data, s)
			if n < 0 {
				return next, XML_ERROR_BAD_CHAR_REF
			}
			if p.characterDataHandler != nil {
				var buf [4]byte
				ln := xmlUTF8Encode(n, buf[:])
				p.reportCharacterData(buf[:ln])
			} else if p.defaultHandler != nil {
				p.reportDefault(enc, data, s, next)
			}

		case XML_TOK_XML_DECL:
			return next, XML_ERROR_MISPLACED_XML_PI
		case XML_TOK_DATA_NEWLINE:
			if p.characterDataHandler != nil {
				p.reportCharacterData(newline)
			} else if p.defaultHandler != nil {
				p.reportDefault(enc, data, s, next)
			}

		case XML_TOK_CDATA_SECT_OPEN:
			if p.startCdataSectionHandler != nil {
				p.beforeHandler()
				p.startCdataSectionHandler(p.handlerArg)
				p.afterHandler()
			} else if p.defaultHandler != nil {
				p.reportDefault(enc, data, s, next)
			}
			closedAt, closed, nextOut, result := doCdataSection(p, enc, data, next, end, haveMore, account)
			if result != XML_ERROR_NONE {
				return nextOut, result
			}
			if !closed {
				p.processor = cdataSectionProcessor
				return nextOut, result
			}
			next = closedAt
			_ = closed

		case XML_TOK_TRAILING_RSQB:
			if haveMore {
				return s, XML_ERROR_NONE
			}
			if p.characterDataHandler != nil {
				if !enc.isUtf8 {
					out := convertUTF8All(enc, data, s, end)
					p.reportCharacterData(out)
				} else {
					p.reportCharacterData(data[s:end])
				}
			} else if p.defaultHandler != nil {
				p.reportDefault(enc, data, s, end)
			}
			if startTagLevel == 0 {
				p.setEventPtr(enc, end)
				return next, XML_ERROR_NO_ELEMENTS
			}
			if p.tagLevel != startTagLevel {
				p.setEventPtr(enc, end)
				return next, XML_ERROR_ASYNC_ENTITY
			}
			return end, XML_ERROR_NONE

		case XML_TOK_DATA_CHARS:
			if p.characterDataHandler != nil {
				if !enc.isUtf8 {
					pos := s
					for {
						from, to, res := enc.utf8Convert(data, pos, next, p.dataBuf, 0)
						p.setEventEndPtr(enc, from)
						p.reportCharacterData(p.dataBuf[:to])
						pos = from
						if res == XML_CONVERT_COMPLETED || res == XML_CONVERT_INPUT_INCOMPLETE {
							break
						}
						p.setEventPtr(enc, pos)
					}
				} else {
					p.reportCharacterData(data[s:next])
				}
			} else if p.defaultHandler != nil {
				p.reportDefault(enc, data, s, next)
			}

		case XML_TOK_PI:
			if !p.reportProcessingInstruction(enc, data, s, next) {
				return next, XML_ERROR_NO_MEMORY
			}
		case XML_TOK_COMMENT:
			if !p.reportComment(enc, data, s, next) {
				return next, XML_ERROR_NO_MEMORY
			}
		default:
			if p.defaultHandler != nil {
				p.reportDefault(enc, data, s, next)
			}
		}

		switch p.parsingStatus.parsing {
		case XML_SUSPENDED:
			p.setEventPtr(enc, next)
			return next, XML_ERROR_NONE
		case XML_FINISHED:
			p.setEventPtr(enc, next)
			return next, XML_ERROR_ABORTED
		case XML_PARSING:
			if p.reenter {
				return next, XML_ERROR_NONE
			}
			fallthrough
		default:
			p.setEventPtr(enc, next)
			s = next
		}
	}
}

func (p *Parser) freeBindings(bindings *binding) {
	for bindings != nil {
		b := bindings
		if p.endNamespaceDeclHandler != nil {
			p.beforeHandler()
			p.endNamespaceDeclHandler(p.handlerArg, b.prefix.name)
			p.afterHandler()
		}
		bindings = bindings.nextTagBinding
		b.nextTagBinding = p.freeBindingList
		p.freeBindingList = b
		b.prefix.binding = b.prevPrefixBinding
	}
}

func cdataSectionProcessor(p *Parser, data []byte, start, end int) (int, XMLError) {
	closedAt, closed, nextOut, result := doCdataSection(p, p.encoding, data, start, end, !p.parsingStatus.finalBuffer, XML_ACCOUNT_DIRECT)
	if result != XML_ERROR_NONE {
		return nextOut, result
	}
	if closed {
		if p.parentParser != nil {
			p.processor = externalEntityContentProcessor
			return externalEntityContentProcessor(p, data, closedAt, end)
		}
		p.processor = contentProcessor
		return contentProcessor(p, data, closedAt, end)
	}
	return nextOut, result
}

func doCdataSection(p *Parser, enc *encoding, data []byte, s, end int, haveMore bool, account xmlAccount) (closedAt int, closed bool, nextOut int, err XMLError) {
	p.setEvent(enc, s, s)
	closed = false
	for {
		next := s
		tok, nextTok := xmlTok(enc, XML_CDATA_SECTION_STATE, data, s, end)
		if nextTok >= 0 {
			next = nextTok
		}
		if !accountingDiffTolerated(p, tok, next-s, account) {
			return 0, false, next, XML_ERROR_AMPLIFICATION_LIMIT_BREACH
		}
		p.setEventEndPtr(enc, next)
		switch tok {
		case XML_TOK_CDATA_SECT_CLOSE:
			if p.endCdataSectionHandler != nil {
				p.beforeHandler()
				p.endCdataSectionHandler(p.handlerArg)
				p.afterHandler()
			} else if p.defaultHandler != nil {
				p.reportDefault(enc, data, s, next)
			}
			p.setErrorEndPtr(enc, next)
			if p.parsingStatus.parsing == XML_FINISHED {
				return next, true, next, XML_ERROR_ABORTED
			}
			return next, true, next, XML_ERROR_NONE
		case XML_TOK_DATA_NEWLINE:
			if p.characterDataHandler != nil {
				p.reportCharacterData(newline)
			} else if p.defaultHandler != nil {
				p.reportDefault(enc, data, s, next)
			}
		case XML_TOK_DATA_CHARS:
			if p.characterDataHandler != nil {
				if !enc.isUtf8 {
					pos := s
					for {
						from, to, res := enc.utf8Convert(data, pos, next, p.dataBuf, 0)
						p.setEventEndPtr(enc, next)
						p.reportCharacterData(p.dataBuf[:to])
						pos = from
						if res == XML_CONVERT_COMPLETED || res == XML_CONVERT_INPUT_INCOMPLETE {
							break
						}
						p.setEventPtr(enc, pos)
					}
				} else {
					p.reportCharacterData(data[s:next])
				}
			} else if p.defaultHandler != nil {
				p.reportDefault(enc, data, s, next)
			}
		case XML_TOK_INVALID:
			p.setEventPtr(enc, next)
			return 0, false, next, XML_ERROR_INVALID_TOKEN
		case XML_TOK_PARTIAL_CHAR:
			if haveMore {
				return 0, false, s, XML_ERROR_NONE
			}
			return 0, false, next, XML_ERROR_PARTIAL_CHAR
		case XML_TOK_PARTIAL, XML_TOK_NONE:
			if haveMore {
				return 0, false, s, XML_ERROR_NONE
			}
			return 0, false, next, XML_ERROR_UNCLOSED_CDATA_SECTION
		default:
			p.setEventPtr(enc, next)
			return 0, false, next, XML_ERROR_UNEXPECTED_STATE
		}
		switch p.parsingStatus.parsing {
		case XML_SUSPENDED:
			p.setEventPtr(enc, next)
			return 0, false, next, XML_ERROR_NONE
		case XML_FINISHED:
			p.setEventPtr(enc, next)
			return 0, false, next, XML_ERROR_ABORTED
		case XML_PARSING:
			if p.reenter {
				return 0, false, next, XML_ERROR_UNEXPECTED_STATE
			}
			fallthrough
		default:
			p.setEventPtr(enc, next)
			s = next
		}
	}
}

func internalEntityProcessor(p *Parser, data []byte, s, end int) (int, XMLError) {
	openEntity := p.openInternalEntities
	if openEntity == nil {
		return s, XML_ERROR_UNEXPECTED_STATE
	}
	ent := openEntity.entity
	if ent.hasMore {
		textStart := ent.processed
		textEnd := ent.textLen
		next := textStart
		var result XMLError
		if ent.isParam {
			tok, tokNext := xmlTok(p.internalEncoding, XML_PROLOG_STATE, ent.textPtr, textStart, textEnd)
			if tokNext >= 0 {
				next = tokNext
			}
			next, result = doProlog(p, p.internalEncoding, ent.textPtr, textStart, textEnd, tok, next, false, false, XML_ACCOUNT_ENTITY_EXPANSION)
		} else {
			next, result = doContent(p, openEntity.startTagLevel, p.internalEncoding, ent.textPtr, textStart, textEnd, false, XML_ACCOUNT_ENTITY_EXPANSION)
		}
		if result != XML_ERROR_NONE {
			return next, result
		}
		if textEnd != next && (p.parsingStatus.parsing == XML_SUSPENDED || (p.parsingStatus.parsing == XML_PARSING && p.reenter)) {
			ent.processed = next
			return s, result
		}
		ent.hasMore = false
		if !ent.isParam && openEntity.startTagLevel != p.tagLevel {
			return next, XML_ERROR_ASYNC_ENTITY
		}
		p.reenter = true
		return s, result
	}

	entityTrackingOnClose(p, ent)
	ent.open = false
	p.openInternalEntities = p.openInternalEntities.next
	openEntity.next = p.freeInternalEntities
	p.freeInternalEntities = openEntity
	if p.openInternalEntities == nil {
		if ent.isParam {
			p.processor = prologProcessor
		} else {
			p.processor = contentProcessor
		}
	}
	p.reenter = true
	return s, XML_ERROR_NONE
}

func errorProcessor(p *Parser, data []byte, start, end int) (int, XMLError) {
	return start, p.errorCode
}

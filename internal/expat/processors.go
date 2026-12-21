// Go translation of xmlparse.c's encoding initialization, XML declaration
// processing, processor bootstrap functions and epilog processor.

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

func (p *Parser) xmlTok(state int, data []byte, ptr, end int) (int, int) {
	if p.encoding == initialScanEncoding || p.encoding == initialScanEncodingNS {
		return p.initEncoding.scan(state, data, ptr, end)
	}
	return xmlTok(p.encoding, state, data, ptr, end)
}

func initializeEncoding(p *Parser) XMLError {
	idx := noEnc
	if p.protocolEncodingName != nil {
		idx = getEncodingIndex(xkey(p.protocolEncodingName))
	}
	if idx != unknownEnc {
		p.initEncoding = initEncoding{index: idx, encPtr: &p.encoding, ns: p.ns}
		if p.ns {
			p.encoding = initialScanEncodingNS
		} else {
			p.encoding = initialScanEncoding
		}
		return XML_ERROR_NONE
	}
	return p.handleUnknownEncoding(p.protocolEncodingName)
}

func (p *Parser) handleUnknownEncoding(encodingName xmlString) XMLError {
	if p.unknownEncodingHandler != nil {
		info := &XMLEncoding{}
		for i := range info.Map {
			info.Map[i] = -1
		}
		p.beforeHandler()
		status := p.unknownEncodingHandler(p.unknownEncodingHandlerData, encodingName, info)
		p.afterHandler()

		p.unknownEncodingRelease = info.Release
		p.unknownEncodingData = info.Data

		if status != 0 {
			// The application's convert callback runs as a handler.
			var convert unknownConverter
			if info.Convert != nil {
				infoConvert := info.Convert
				convert = func(_ any, b []byte, pos int) int {
					p.beforeHandler()
					result := infoConvert(p.unknownEncodingData, b, pos)
					p.afterHandler()
					return result
				}
			}
			enc := xmlInitUnknownEncoding(info.Map, convert, p.unknownEncodingData, p.ns)
			if enc != nil {
				p.unknownEncodingMem = enc
				p.encoding = enc
				return XML_ERROR_NONE
			}
		}
		if p.unknownEncodingRelease != nil {
			p.callUnknownEncodingRelease()
		} else {
			p.unknownEncodingData = nil
		}
	}
	return XML_ERROR_UNKNOWN_ENCODING
}

// callUnknownEncodingRelease is callUnknownEncodingRelease: the
// application-defined release callback runs as a handler.
func (p *Parser) callUnknownEncodingRelease() {
	p.beforeHandler()
	p.unknownEncodingRelease(p.unknownEncodingData)
	p.afterHandler()
	p.unknownEncodingRelease = nil
	p.unknownEncodingData = nil
}

func processXmlDecl(p *Parser, isGeneralTextEntity bool, data []byte, s, next int) XMLError {
	if !accountingDiffTolerated(p, XML_TOK_XML_DECL, next-s, XML_ACCOUNT_DIRECT) {
		return XML_ERROR_AMPLIFICATION_LIMIT_BREACH
	}
	enc := p.encoding
	if enc == initialScanEncoding || enc == initialScanEncodingNS {
		// This cannot normally happen: initScan resolves the encoding before
		// returning XML_TOK_XML_DECL. Use UTF-8 as INIT_ENCODING's non-scanner
		// vtable does in C.
		if p.ns {
			enc = utf8EncodingNS
		} else {
			enc = utf8Encoding
		}
	}
	ok, badPtr, versionPtr, versionEndPtr, encodingNamePos, newEncoding, standalone := xmlParseXmlDecl(p.ns, isGeneralTextEntity, enc, data, s, next)
	if !ok {
		p.eventPtr = badPtr
		if isGeneralTextEntity {
			return XML_ERROR_TEXT_DECL
		}
		return XML_ERROR_XML_DECL
	}
	if !isGeneralTextEntity && standalone == 1 {
		p.dtd.standalone = true
		if p.paramEntityParsing == XML_PARAM_ENTITY_PARSING_UNLESS_STANDALONE {
			p.paramEntityParsing = XML_PARAM_ENTITY_PARSING_NEVER
		}
	}
	var storedEncName, storedVersion xmlString
	if p.xmlDeclHandler != nil {
		if encodingNamePos >= 0 {
			storedEncName = p.temp2Pool.storeString(enc, data, encodingNamePos, encodingNamePos+nameLength(enc, data, encodingNamePos))
			if storedEncName == nil {
				return XML_ERROR_NO_MEMORY
			}
		}
		if versionPtr >= 0 {
			storedVersion = p.temp2Pool.storeString(enc, data, versionPtr, versionEndPtr-enc.minBytesPerChar)
			if storedVersion == nil {
				return XML_ERROR_NO_MEMORY
			}
		}
		p.beforeHandler()
		p.xmlDeclHandler(p.handlerArg, storedVersion, storedEncName, standalone)
		p.afterHandler()
	} else if p.defaultHandler != nil {
		p.reportDefault(enc, data, s, next)
	}
	if p.protocolEncodingName == nil {
		if newEncoding != nil {
			if newEncoding.minBytesPerChar != enc.minBytesPerChar || (newEncoding.minBytesPerChar == 2 && newEncoding != enc) {
				p.eventPtr = encodingNamePos
				return XML_ERROR_INCORRECT_ENCODING
			}
			p.encoding = newEncoding
		} else if encodingNamePos >= 0 {
			if storedEncName == nil {
				storedEncName = p.temp2Pool.storeString(enc, data, encodingNamePos, encodingNamePos+nameLength(enc, data, encodingNamePos))
				if storedEncName == nil {
					return XML_ERROR_NO_MEMORY
				}
			}
			result := p.handleUnknownEncoding(storedEncName)
			p.temp2Pool.discard()
			if result == XML_ERROR_UNKNOWN_ENCODING {
				p.eventPtr = encodingNamePos
			}
			return result
		}
	}
	if storedEncName != nil || storedVersion != nil {
		p.temp2Pool.discard()
	}
	return XML_ERROR_NONE
}

func prologInitProcessor(p *Parser, data []byte, start, end int) (int, XMLError) {
	if result := initializeEncoding(p); result != XML_ERROR_NONE {
		return start, result
	}
	p.processor = prologProcessor
	return prologProcessor(p, data, start, end)
}

func externalParEntInitProcessor(p *Parser, data []byte, start, end int) (int, XMLError) {
	if result := initializeEncoding(p); result != XML_ERROR_NONE {
		return start, result
	}
	p.dtd.paramEntityRead = true
	if p.prologState.inEntityValue {
		p.processor = entityValueInitProcessor
		return entityValueInitProcessor(p, data, start, end)
	}
	p.processor = externalParEntProcessor
	return externalParEntProcessor(p, data, start, end)
}

func entityValueInitProcessor(p *Parser, data []byte, s, end int) (int, XMLError) {
	start := s
	next := start
	p.eventPtr = start
	for {
		tok, tokNext := p.xmlTok(XML_PROLOG_STATE, data, start, end)
		if tokNext >= 0 {
			next = tokNext
		}
		p.eventEndPtr = next
		if tok <= 0 {
			if !p.parsingStatus.finalBuffer && tok != XML_TOK_INVALID {
				return s, XML_ERROR_NONE
			}
			switch tok {
			case XML_TOK_INVALID:
				return next, XML_ERROR_INVALID_TOKEN
			case XML_TOK_PARTIAL:
				return next, XML_ERROR_UNCLOSED_TOKEN
			case XML_TOK_PARTIAL_CHAR:
				return next, XML_ERROR_PARTIAL_CHAR
			}
			_, err := p.storeEntityValue(p.encoding, data, s, end, XML_ACCOUNT_DIRECT)
			return s, err
		} else if tok == XML_TOK_XML_DECL {
			if result := processXmlDecl(p, false, data, start, next); result != XML_ERROR_NONE {
				return next, result
			}
			if p.parsingStatus.parsing == XML_FINISHED {
				return next, XML_ERROR_ABORTED
			}
			p.errorEndPtr = next
			p.processor = entityValueProcessor
			return entityValueProcessor(p, data, next, end)
		} else if tok == XML_TOK_BOM {
			if !accountingDiffTolerated(p, tok, next-s, XML_ACCOUNT_DIRECT) {
				return next, XML_ERROR_AMPLIFICATION_LIMIT_BREACH
			}
			p.errorEndPtr = next
			s = next
		} else if tok == XML_TOK_INSTANCE_START {
			p.errorEndPtr = next
			return next, XML_ERROR_SYNTAX
		}
		start = next
		p.eventPtr = start
	}
}

func externalParEntProcessor(p *Parser, data []byte, s, end int) (int, XMLError) {
	next := s
	tok, tokNext := p.xmlTok(XML_PROLOG_STATE, data, s, end)
	if tokNext >= 0 {
		next = tokNext
	}
	if tok <= 0 {
		if !p.parsingStatus.finalBuffer && tok != XML_TOK_INVALID {
			return s, XML_ERROR_NONE
		}
		switch tok {
		case XML_TOK_INVALID:
			return next, XML_ERROR_INVALID_TOKEN
		case XML_TOK_PARTIAL:
			return next, XML_ERROR_UNCLOSED_TOKEN
		case XML_TOK_PARTIAL_CHAR:
			return next, XML_ERROR_PARTIAL_CHAR
		}
	} else if tok == XML_TOK_BOM {
		if !accountingDiffTolerated(p, tok, next-s, XML_ACCOUNT_DIRECT) {
			return next, XML_ERROR_AMPLIFICATION_LIMIT_BREACH
		}
		s = next
		tok, tokNext = p.xmlTok(XML_PROLOG_STATE, data, s, end)
		if tokNext >= 0 {
			next = tokNext
		}
	}
	p.processor = prologProcessor
	return doProlog(p, p.encoding, data, s, end, tok, next, !p.parsingStatus.finalBuffer, true, XML_ACCOUNT_DIRECT)
}

func entityValueProcessor(p *Parser, data []byte, s, end int) (int, XMLError) {
	start := s
	next := s
	enc := p.encoding
	for {
		tok, tokNext := xmlTok(enc, XML_PROLOG_STATE, data, start, end)
		if tokNext >= 0 {
			next = tokNext
		}
		if tok <= 0 {
			if !p.parsingStatus.finalBuffer && tok != XML_TOK_INVALID {
				return s, XML_ERROR_NONE
			}
			switch tok {
			case XML_TOK_INVALID:
				return next, XML_ERROR_INVALID_TOKEN
			case XML_TOK_PARTIAL:
				return next, XML_ERROR_UNCLOSED_TOKEN
			case XML_TOK_PARTIAL_CHAR:
				return next, XML_ERROR_PARTIAL_CHAR
			}
			_, err := p.storeEntityValue(enc, data, s, end, XML_ACCOUNT_DIRECT)
			return s, err
		} else if tok == XML_TOK_INSTANCE_START {
			p.errorEndPtr = next
			return next, XML_ERROR_SYNTAX
		}
		start = next
	}
}

func prologProcessor(p *Parser, data []byte, s, end int) (int, XMLError) {
	next := s
	tok, tokNext := p.xmlTok(XML_PROLOG_STATE, data, s, end)
	if tokNext >= 0 {
		next = tokNext
	}
	return doProlog(p, p.encoding, data, s, end, tok, next, !p.parsingStatus.finalBuffer, true, XML_ACCOUNT_DIRECT)
}

func epilogProcessor(p *Parser, data []byte, s, end int) (int, XMLError) {
	p.processor = epilogProcessor
	p.eventPtr = s
	for {
		next := s
		tok, tokNext := xmlTok(p.encoding, XML_PROLOG_STATE, data, s, end)
		if tokNext >= 0 {
			next = tokNext
		}
		if !accountingDiffTolerated(p, tok, next-s, XML_ACCOUNT_DIRECT) {
			return next, XML_ERROR_AMPLIFICATION_LIMIT_BREACH
		}
		p.eventEndPtr = next
		switch tok {
		case -XML_TOK_PROLOG_S:
			if p.defaultHandler != nil {
				p.reportDefault(p.encoding, data, s, next)
				if p.parsingStatus.parsing == XML_FINISHED {
					return next, XML_ERROR_ABORTED
				}
			}
			return next, XML_ERROR_NONE
		case XML_TOK_NONE:
			return s, XML_ERROR_NONE
		case XML_TOK_PROLOG_S:
			if p.defaultHandler != nil {
				p.reportDefault(p.encoding, data, s, next)
			}
		case XML_TOK_PI:
			if !p.reportProcessingInstruction(p.encoding, data, s, next) {
				return next, XML_ERROR_NO_MEMORY
			}
		case XML_TOK_COMMENT:
			if !p.reportComment(p.encoding, data, s, next) {
				return next, XML_ERROR_NO_MEMORY
			}
		case XML_TOK_INVALID:
			p.eventPtr = next
			return next, XML_ERROR_INVALID_TOKEN
		case XML_TOK_PARTIAL:
			if !p.parsingStatus.finalBuffer {
				return s, XML_ERROR_NONE
			}
			return next, XML_ERROR_UNCLOSED_TOKEN
		case XML_TOK_PARTIAL_CHAR:
			if !p.parsingStatus.finalBuffer {
				return s, XML_ERROR_NONE
			}
			return next, XML_ERROR_PARTIAL_CHAR
		default:
			return next, XML_ERROR_JUNK_AFTER_DOC_ELEMENT
		}
		switch p.parsingStatus.parsing {
		case XML_SUSPENDED:
			p.eventPtr = next
			return next, XML_ERROR_NONE
		case XML_FINISHED:
			p.eventPtr = next
			return next, XML_ERROR_ABORTED
		case XML_PARSING:
			if p.reenter {
				return next, XML_ERROR_UNEXPECTED_STATE
			}
			fallthrough
		default:
			p.eventPtr = next
			s = next
		}
	}
}

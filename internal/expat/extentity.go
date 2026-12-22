// Go translation of xmlparse.c's external-entity parser construction,
// DTD copying and external-entity bootstrap processors.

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

func copyEntityTable(p *Parser, newTable *map[string]*entity, newPool *stringPool, oldTable map[string]*entity) bool {
	var cachedOldBase, cachedNewBase xmlString
	for _, oldE := range oldTable {
		name := newPool.copyString(oldE.name)
		if name == nil {
			return false
		}
		newE := lookupEntity(p, newTable, name, true)
		if newE == nil {
			return false
		}
		if oldE.systemID != nil {
			tem := newPool.copyString(oldE.systemID)
			if tem == nil {
				return false
			}
			newE.systemID = tem
			if oldE.base != nil {
				if xkey(cachedOldBase) != xkey(oldE.base) {
					cachedOldBase = oldE.base
					cachedNewBase = newPool.copyString(oldE.base)
					if cachedNewBase == nil {
						return false
					}
				}
				newE.base = cachedNewBase
			}
			if oldE.publicID != nil {
				tem := newPool.copyString(oldE.publicID)
				if tem == nil {
					return false
				}
				newE.publicID = tem
			}
			if oldE.notation != nil {
				tem := newPool.copyString(oldE.notation)
				if tem == nil {
					return false
				}
				newE.notation = tem
			}
		} else if oldE.textPtr != nil {
			tem := newPool.copyStringN(oldE.textPtr, oldE.textLen)
			if tem == nil {
				return false
			}
			newE.textPtr = tem
			newE.textLen = oldE.textLen
			newE.scanPtr = 0
		}
		newE.isParam = oldE.isParam
		newE.isInternal = oldE.isInternal
	}
	return true
}

func dtdCopy(oldParser *Parser, newDtd *dtd, oldDtd *dtd) bool {
	// Copy the prefix table.
	for _, oldP := range oldDtd.prefixes {
		name := newDtd.pool.copyString(oldP.name)
		if name == nil {
			return false
		}
		if lookupPrefixInTable(newDtd, name) == nil {
			return false
		}
	}

	// Copy the attribute id table. The "scratch byte before the name" of C
	// is the specified flag, a first-class field here.
	for _, oldA := range oldDtd.attributeIDs {
		name := newDtd.pool.copyString(oldA.name)
		if name == nil {
			return false
		}
		key := xkey(name)
		newA := newDtd.attributeIDs[key]
		if newA == nil {
			if !newDtd.owner.trackAlloc(attributeIDAllocSize + mallocHeader) {
				return false
			}
			newA = &attributeID{name: xdup(name)}
			newDtd.attributeIDs[key] = newA
		}
		newA.maybeTokenized = oldA.maybeTokenized
		if oldA.prefix != nil {
			newA.xmlns = oldA.xmlns
			if oldA.prefix == &oldDtd.defaultPrefix {
				newA.prefix = &newDtd.defaultPrefix
			} else {
				newA.prefix = newDtd.prefixes[xkey(oldA.prefix.name)]
			}
		}
	}

	// Copy the element type table.
	for _, oldE := range oldDtd.elementTypes {
		name := newDtd.pool.copyString(oldE.name)
		if name == nil {
			return false
		}
		key := xkey(name)
		newE := newDtd.elementTypes[key]
		if newE == nil {
			if !newDtd.owner.trackAlloc(elementTypeAllocSize + mallocHeader) {
				return false
			}
			newE = newElementType(xdup(name))
			newDtd.elementTypes[key] = newE
		}
		if oldE.idAtt != nil {
			newE.idAtt = newDtd.attributeIDs[xkey(oldE.idAtt.name)]
		}
		newE.nDefaultAtts = oldE.nDefaultAtts
		if oldE.prefix != nil {
			newE.prefix = newDtd.prefixes[xkey(oldE.prefix.name)]
		}
		for i := 0; i < oldE.nDefaultAtts && i < len(oldE.defaultAtts); i++ {
			oldDA := &oldE.defaultAtts[i]
			nd := defaultAttribute{
				id:      newDtd.attributeIDs[xkey(oldDA.id.name)],
				isCdata: oldDA.isCdata,
			}
			if oldDA.value != nil {
				nd.value = newDtd.pool.copyString(oldDA.value)
				if nd.value == nil {
					return false
				}
			}
			newE.defaultAtts = append(newE.defaultAtts, nd)
			if _, initialized := newE.defaultAttsMap[xkey(nd.id.name)]; !initialized {
				newE.defaultAttsMap[xkey(nd.id.name)] = i
			}
		}
	}

	// Copy the entity tables.
	if !copyEntityTable(newDtd.owner, &newDtd.generalEntities, &newDtd.pool, oldDtd.generalEntities) {
		return false
	}
	if !copyEntityTable(newDtd.owner, &newDtd.paramEntities, &newDtd.pool, oldDtd.paramEntities) {
		return false
	}
	newDtd.paramEntityRead = oldDtd.paramEntityRead

	newDtd.keepProcessing = oldDtd.keepProcessing
	newDtd.hasParamEntityRefs = oldDtd.hasParamEntityRefs
	newDtd.standalone = oldDtd.standalone

	// Don't want deep copying for scaffolding
	newDtd.in_eldecl = oldDtd.in_eldecl
	newDtd.scaffold = oldDtd.scaffold
	newDtd.contentStringLen = oldDtd.contentStringLen
	newDtd.scaffSize = oldDtd.scaffSize
	newDtd.scaffLevel = oldDtd.scaffLevel
	newDtd.scaffIndex = oldDtd.scaffIndex

	return true
}

func lookupPrefixInTable(d *dtd, name xmlString) *prefixT {
	key := xkey(name)
	if pr := d.prefixes[key]; pr != nil {
		return pr
	}
	if !d.owner.trackAlloc(prefixAllocSize + mallocHeader) {
		return nil
	}
	pr := &prefixT{name: xdup(name)}
	d.prefixes[key] = pr
	return pr
}

// ExternalEntityParserCreate is XML_ExternalEntityParserCreate.
func (oldParser *Parser) ExternalEntityParserCreate(context, encodingName xmlString) *Parser {
	var newDtd *dtd
	if context == nil {
		newDtd = oldParser.dtd
	}

	var parser *Parser
	if oldParser.ns {
		parser = parserCreate(encodingName, oldParser.namespaceSeparator, true, newDtd, oldParser)
	} else {
		parser = parserCreate(encodingName, 0, false, newDtd, oldParser)
	}
	if parser == nil {
		return nil
	}

	if oldParser.inEntityRefHandler != 0 {
		oldParser.entityParsers = append(oldParser.entityParsers, parser)
	}

	parser.startElementHandler = oldParser.startElementHandler
	parser.endElementHandler = oldParser.endElementHandler
	parser.characterDataHandler = oldParser.characterDataHandler
	parser.processingInstructionHandler = oldParser.processingInstructionHandler
	parser.commentHandler = oldParser.commentHandler
	parser.startCdataSectionHandler = oldParser.startCdataSectionHandler
	parser.endCdataSectionHandler = oldParser.endCdataSectionHandler
	parser.defaultHandler = oldParser.defaultHandler
	parser.unparsedEntityDeclHandler = oldParser.unparsedEntityDeclHandler
	parser.notationDeclHandler = oldParser.notationDeclHandler
	parser.startNamespaceDeclHandler = oldParser.startNamespaceDeclHandler
	parser.endNamespaceDeclHandler = oldParser.endNamespaceDeclHandler
	parser.notStandaloneHandler = oldParser.notStandaloneHandler
	parser.externalEntityRefHandler = oldParser.externalEntityRefHandler
	parser.skippedEntityHandler = oldParser.skippedEntityHandler
	parser.unknownEncodingHandler = oldParser.unknownEncodingHandler
	parser.unknownEncodingHandlerData = oldParser.unknownEncodingHandlerData
	parser.elementDeclHandler = oldParser.elementDeclHandler
	parser.attlistDeclHandler = oldParser.attlistDeclHandler
	parser.entityDeclHandler = oldParser.entityDeclHandler
	parser.xmlDeclHandler = oldParser.xmlDeclHandler
	parser.declElementType = oldParser.declElementType

	parser.userData = oldParser.userData
	if oldParser.handlerArg == oldParser.userData {
		parser.handlerArg = parser.userData
	} else {
		parser.handlerArg = parser
	}
	if oldParser.externalEntityRefHandlerArg != oldParser {
		parser.externalEntityRefHandlerArg = oldParser.externalEntityRefHandlerArg
	}
	parser.defaultExpandInternalEntities = oldParser.defaultExpandInternalEntities
	parser.nsTriplets = oldParser.nsTriplets
	parser.hashSecretSalt = oldParser.hashSecretSalt
	parser.hashSecretSaltSet = oldParser.hashSecretSaltSet
	parser.reparseDeferralEnabled = oldParser.reparseDeferralEnabled
	parser.parentParser = oldParser
	parser.paramEntityParsing = oldParser.paramEntityParsing
	parser.prologState.inEntityValue = oldParser.prologState.inEntityValue
	if context != nil {
		if !dtdCopy(oldParser, parser.dtd, oldParser.dtd) || !parser.setContext(context) {
			return nil
		}
		parser.processor = externalEntityInitProcessor
	} else {
		// The DTD is shared with the root parser; setContext must not run.
		parser.isParamEntity = true
		xmlPrologStateInitExternalEntity(&parser.prologState)
		parser.processor = externalParEntInitProcessor
	}
	return parser
}

func externalEntityInitProcessor(p *Parser, data []byte, start, end int) (int, XMLError) {
	if result := initializeEncoding(p); result != XML_ERROR_NONE {
		return start, result
	}
	p.processor = externalEntityInitProcessor2
	return externalEntityInitProcessor2(p, data, start, end)
}

func externalEntityInitProcessor2(p *Parser, data []byte, start, end int) (int, XMLError) {
	next := start // xmlTok doesn't always set next
	tok, tokNext := p.xmlTok(XML_CONTENT_STATE, data, start, end)
	if tokNext >= 0 {
		next = tokNext
	}
	switch tok {
	case XML_TOK_BOM:
		if !accountingDiffTolerated(p, tok, next-start, XML_ACCOUNT_DIRECT) {
			return next, XML_ERROR_AMPLIFICATION_LIMIT_BREACH
		}
		// At end of buffer, defer so the text declaration is not skipped.
		if next == end && !p.parsingStatus.finalBuffer {
			return next, XML_ERROR_NONE
		}
		start = next
	case XML_TOK_PARTIAL:
		if !p.parsingStatus.finalBuffer {
			return start, XML_ERROR_NONE
		}
		p.eventPtr = start
		return next, XML_ERROR_UNCLOSED_TOKEN
	case XML_TOK_PARTIAL_CHAR:
		if !p.parsingStatus.finalBuffer {
			return start, XML_ERROR_NONE
		}
		p.eventPtr = start
		return next, XML_ERROR_PARTIAL_CHAR
	case XML_TOK_NONE:
		// C sets *endPtr = start when the buffer is not final; with a final
		// buffer *endPtr keeps its value, which is start here too.
		return start, XML_ERROR_NONE
	}
	p.processor = externalEntityInitProcessor3
	return externalEntityInitProcessor3(p, data, start, end)
}

func externalEntityInitProcessor3(p *Parser, data []byte, start, end int) (int, XMLError) {
	next := start
	p.eventPtr = start
	tok, tokNext := p.xmlTok(XML_CONTENT_STATE, data, start, end)
	if tokNext >= 0 {
		next = tokNext
	}
	// Note: these bytes are accounted later in processXmlDecl /
	// externalEntityContentProcessor.
	p.eventEndPtr = next

	switch tok {
	case XML_TOK_XML_DECL:
		if result := processXmlDecl(p, true, data, start, next); result != XML_ERROR_NONE {
			return next, result
		}
		switch p.parsingStatus.parsing {
		case XML_SUSPENDED:
			return next, XML_ERROR_NONE
		case XML_FINISHED:
			return next, XML_ERROR_ABORTED
		case XML_PARSING:
			if p.reenter {
				return next, XML_ERROR_UNEXPECTED_STATE
			}
			fallthrough
		default:
			start = next
		}
	case XML_TOK_PARTIAL:
		if !p.parsingStatus.finalBuffer {
			return start, XML_ERROR_NONE
		}
		return next, XML_ERROR_UNCLOSED_TOKEN
	case XML_TOK_PARTIAL_CHAR:
		if !p.parsingStatus.finalBuffer {
			return start, XML_ERROR_NONE
		}
		return next, XML_ERROR_PARTIAL_CHAR
	}
	p.processor = externalEntityContentProcessor
	p.tagLevel = 1
	return externalEntityContentProcessor(p, data, start, end)
}

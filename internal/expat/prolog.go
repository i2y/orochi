// Go translation of xmlparse.c's doProlog, the central DTD/prolog dispatcher.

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

var (
	externalSubsetName = xmlString("#")
	atypeCDATA         = xmlString("CDATA")
	atypeID            = xmlString("ID")
	atypeIDREF         = xmlString("IDREF")
	atypeIDREFS        = xmlString("IDREFS")
	atypeENTITY        = xmlString("ENTITY")
	atypeENTITIES      = xmlString("ENTITIES")
	atypeNMTOKEN       = xmlString("NMTOKEN")
	atypeNMTOKENS      = xmlString("NMTOKENS")
	notationPrefix     = xmlString("NOTATION(")
	enumValueSep       = xmlString("|")
	enumValueStart     = xmlString("(")
)

func doProlog(p *Parser, enc *encoding, data []byte, s, end, tok, next int, haveMore, allowClosingDoctype bool, account xmlAccount) (int, XMLError) {
	dtd := p.dtd
	var quant XMLContentQuant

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

	for {
		var role int
		handleDefault := true
		setEvent(s)
		setEventEnd(next)
		if tok <= 0 {
			if haveMore && tok != XML_TOK_INVALID {
				return s, XML_ERROR_NONE
			}
			switch tok {
			case XML_TOK_INVALID:
				setEvent(next)
				return next, XML_ERROR_INVALID_TOKEN
			case XML_TOK_PARTIAL:
				return next, XML_ERROR_UNCLOSED_TOKEN
			case XML_TOK_PARTIAL_CHAR:
				return next, XML_ERROR_PARTIAL_CHAR
			case -XML_TOK_PROLOG_S:
				tok = -tok
			case XML_TOK_NONE:
				// for internal PE NOT referenced between declarations
				if useInternalEvents && !p.openInternalEntities.betweenDecl {
					return s, XML_ERROR_NONE
				}
				// WFC: PE Between Declarations
				if p.isParamEntity || useInternalEvents {
					if xmlTokenRole(&p.prologState, XML_TOK_NONE, enc, data, end, end) == XML_ROLE_ERROR {
						return next, XML_ERROR_INCOMPLETE_PE
					}
					return s, XML_ERROR_NONE
				}
				return next, XML_ERROR_NO_ELEMENTS
			default:
				tok = -tok
				next = end
			}
		}
		role = xmlTokenRole(&p.prologState, tok, enc, data, s, next)
		switch role {
		case XML_ROLE_INSTANCE_START, XML_ROLE_XML_DECL, XML_ROLE_TEXT_DECL:
			// bytes accounted in contentProcessor / processXmlDecl
		default:
			if !accountingDiffTolerated(p, tok, next-s, account) {
				return next, XML_ERROR_AMPLIFICATION_LIMIT_BREACH
			}
		}

		// checkAttListDeclHandler inlined via closure state
		checkAttlist := func() {
			if dtd.keepProcessing && p.attlistDeclHandler != nil {
				handleDefault = false
			}
		}

		switch role {
		case XML_ROLE_XML_DECL:
			if result := processXmlDecl(p, false, data, s, next); result != XML_ERROR_NONE {
				return next, result
			}
			enc = p.encoding
			handleDefault = false

		case XML_ROLE_DOCTYPE_NAME:
			if p.startDoctypeDeclHandler != nil {
				p.doctypeName = p.tempPool.storeString(enc, data, s, next)
				if p.doctypeName == nil {
					return next, XML_ERROR_NO_MEMORY
				}
				p.tempPool.finish()
				p.doctypePubid = nil
				handleDefault = false
			}
			p.doctypeSysid = nil // always initialize to NULL

		case XML_ROLE_DOCTYPE_INTERNAL_SUBSET:
			if p.startDoctypeDeclHandler != nil {
				p.beforeHandler()
				p.startDoctypeDeclHandler(p.handlerArg, p.doctypeName, p.doctypeSysid, p.doctypePubid, 1)
				p.afterHandler()
				p.doctypeName = nil
				p.tempPool.discard()
				handleDefault = false
			}

		case XML_ROLE_TEXT_DECL:
			if result := processXmlDecl(p, true, data, s, next); result != XML_ERROR_NONE {
				return next, result
			}
			enc = p.encoding
			handleDefault = false

		case XML_ROLE_DOCTYPE_PUBLIC_ID, XML_ROLE_ENTITY_PUBLIC_ID:
			alreadyChecked := false
			if role == XML_ROLE_DOCTYPE_PUBLIC_ID {
				p.useForeignDTD = false
				p.declEntity = lookupEntity(p, &dtd.paramEntities, externalSubsetName, true)
				if p.declEntity == nil {
					return next, XML_ERROR_NO_MEMORY
				}
				dtd.hasParamEntityRefs = true
				if p.startDoctypeDeclHandler != nil {
					if ok, bad := xmlIsPublicID(enc, data, s, next); !ok {
						setEvent(bad)
						return next, XML_ERROR_PUBLICID
					}
					pubId := p.tempPool.storeString(enc, data, s+enc.minBytesPerChar, next-enc.minBytesPerChar)
					if pubId == nil {
						return next, XML_ERROR_NO_MEMORY
					}
					pubId = normalizePublicID(pubId)
					p.tempPool.finish()
					p.doctypePubid = pubId
					handleDefault = false
					alreadyChecked = true
				}
			}
			if !alreadyChecked {
				if ok, bad := xmlIsPublicID(enc, data, s, next); !ok {
					setEvent(bad)
					return next, XML_ERROR_PUBLICID
				}
			}
			if dtd.keepProcessing && p.declEntity != nil {
				tem := dtd.pool.storeString(enc, data, s+enc.minBytesPerChar, next-enc.minBytesPerChar)
				if tem == nil {
					return next, XML_ERROR_NO_MEMORY
				}
				p.declEntity.publicID = normalizePublicID(tem)
				dtd.pool.finish()
				if p.entityDeclHandler != nil && role == XML_ROLE_ENTITY_PUBLIC_ID {
					handleDefault = false
				}
			}

		case XML_ROLE_DOCTYPE_CLOSE:
			if !allowClosingDoctype {
				// Must not close doctype from within expanded parameter entities
				return next, XML_ERROR_INVALID_TOKEN
			}
			if p.doctypeName != nil && p.startDoctypeDeclHandler != nil {
				p.beforeHandler()
				p.startDoctypeDeclHandler(p.handlerArg, p.doctypeName, p.doctypeSysid, p.doctypePubid, 0)
				p.afterHandler()
				p.tempPool.discard()
				handleDefault = false
			}
			// doctypeSysid non-NULL indicates an external subset even without handler
			if p.doctypeSysid != nil || p.useForeignDTD {
				hadParamEntityRefs := dtd.hasParamEntityRefs
				dtd.hasParamEntityRefs = true
				if p.paramEntityParsing != XML_PARAM_ENTITY_PARSING_NEVER && p.externalEntityRefHandler != nil {
					ent := lookupEntity(p, &dtd.paramEntities, externalSubsetName, true)
					if ent == nil {
						return next, XML_ERROR_NO_MEMORY
					}
					if p.useForeignDTD {
						ent.base = p.curBase
					}
					dtd.paramEntityRead = false
					if p.callExternalEntityRefHandler(nil, ent.base, ent.systemID, ent.publicID) == 0 {
						return next, XML_ERROR_EXTERNAL_ENTITY_HANDLING
					}
					if dtd.paramEntityRead {
						if !dtd.standalone && p.notStandaloneHandler != nil && p.callNotStandaloneHandler() == 0 {
							return next, XML_ERROR_NOT_STANDALONE
						}
					} else if p.doctypeSysid == nil {
						dtd.hasParamEntityRefs = hadParamEntityRefs
					}
					// end of DTD - no need to update dtd.keepProcessing
				}
				p.useForeignDTD = false
			}
			if p.endDoctypeDeclHandler != nil {
				p.beforeHandler()
				p.endDoctypeDeclHandler(p.handlerArg)
				p.afterHandler()
				handleDefault = false
			}

		case XML_ROLE_INSTANCE_START:
			// if there is no DOCTYPE declaration then now is the
			// last chance to read the foreign DTD
			if p.useForeignDTD {
				hadParamEntityRefs := dtd.hasParamEntityRefs
				dtd.hasParamEntityRefs = true
				if p.paramEntityParsing != XML_PARAM_ENTITY_PARSING_NEVER && p.externalEntityRefHandler != nil {
					ent := lookupEntity(p, &dtd.paramEntities, externalSubsetName, true)
					if ent == nil {
						return next, XML_ERROR_NO_MEMORY
					}
					ent.base = p.curBase
					dtd.paramEntityRead = false
					if p.callExternalEntityRefHandler(nil, ent.base, ent.systemID, ent.publicID) == 0 {
						return next, XML_ERROR_EXTERNAL_ENTITY_HANDLING
					}
					if dtd.paramEntityRead {
						if !dtd.standalone && p.notStandaloneHandler != nil && p.callNotStandaloneHandler() == 0 {
							return next, XML_ERROR_NOT_STANDALONE
						}
					} else {
						dtd.hasParamEntityRefs = hadParamEntityRefs
					}
				}
			}
			p.processor = contentProcessor
			return contentProcessor(p, data, s, end)

		case XML_ROLE_ATTLIST_ELEMENT_NAME:
			p.declElementType = getElementType(p, enc, data, s, next)
			if p.declElementType == nil {
				return next, XML_ERROR_NO_MEMORY
			}
			checkAttlist()

		case XML_ROLE_ATTRIBUTE_NAME:
			p.declAttributeID = getAttributeID(p, enc, data, s, next)
			if p.declAttributeID == nil {
				return next, XML_ERROR_NO_MEMORY
			}
			p.declAttributeIsCdata = false
			p.declAttributeType = nil
			p.declAttributeTypeAcc = nil
			p.declAttributeIsID = false
			checkAttlist()

		case XML_ROLE_ATTRIBUTE_TYPE_CDATA:
			p.declAttributeIsCdata = true
			p.declAttributeType = atypeCDATA
			checkAttlist()

		case XML_ROLE_ATTRIBUTE_TYPE_ID:
			p.declAttributeIsID = true
			p.declAttributeType = atypeID
			checkAttlist()

		case XML_ROLE_ATTRIBUTE_TYPE_IDREF:
			p.declAttributeType = atypeIDREF
			checkAttlist()

		case XML_ROLE_ATTRIBUTE_TYPE_IDREFS:
			p.declAttributeType = atypeIDREFS
			checkAttlist()

		case XML_ROLE_ATTRIBUTE_TYPE_ENTITY:
			p.declAttributeType = atypeENTITY
			checkAttlist()

		case XML_ROLE_ATTRIBUTE_TYPE_ENTITIES:
			p.declAttributeType = atypeENTITIES
			checkAttlist()

		case XML_ROLE_ATTRIBUTE_TYPE_NMTOKEN:
			p.declAttributeType = atypeNMTOKEN
			checkAttlist()

		case XML_ROLE_ATTRIBUTE_TYPE_NMTOKENS:
			p.declAttributeType = atypeNMTOKENS
			checkAttlist()

		case XML_ROLE_ATTRIBUTE_ENUM_VALUE, XML_ROLE_ATTRIBUTE_NOTATION_VALUE:
			if dtd.keepProcessing && p.attlistDeclHandler != nil {
				var prefix xmlString
				if p.declAttributeType != nil {
					prefix = enumValueSep
				} else if role == XML_ROLE_ATTRIBUTE_NOTATION_VALUE {
					prefix = notationPrefix
				} else {
					prefix = enumValueStart
				}
				// C accumulates the type in tempPool, whose memory declAttributeType
				// views live. Here the accumulation buffer is explicit instead.
				if !p.tempPool.appendString(prefix) {
					return next, XML_ERROR_NO_MEMORY
				}
				if !p.tempPool.append(enc, data, s, next) {
					return next, XML_ERROR_NO_MEMORY
				}
				p.declAttributeTypeAcc = append(p.declAttributeTypeAcc, p.tempPool.finish()...)
				p.declAttributeType = p.declAttributeTypeAcc
				handleDefault = false
			}

		case XML_ROLE_IMPLIED_ATTRIBUTE_VALUE, XML_ROLE_REQUIRED_ATTRIBUTE_VALUE:
			if dtd.keepProcessing {
				if !defineAttribute(p.declElementType, p.declAttributeID, p.declAttributeIsCdata, p.declAttributeIsID, nil, p) {
					return next, XML_ERROR_NO_MEMORY
				}
				if p.attlistDeclHandler != nil && p.declAttributeType != nil {
					if p.declAttributeType[0] == '(' ||
						(p.declAttributeType[0] == 'N' && len(p.declAttributeType) > 1 && p.declAttributeType[1] == 'O') {
						// Enumerated or Notation type
						p.declAttributeTypeAcc = append(p.declAttributeTypeAcc, ')')
						p.declAttributeType = p.declAttributeTypeAcc
					}
					setEventEnd(s)
					isreq := 0
					if role == XML_ROLE_REQUIRED_ATTRIBUTE_VALUE {
						isreq = 1
					}
					p.beforeHandler()
					p.attlistDeclHandler(p.handlerArg, p.declElementType.name, p.declAttributeID.name, p.declAttributeType, nil, isreq)
					p.afterHandler()
					handleDefault = false
				}
			}
			p.tempPool.discard()

		case XML_ROLE_DEFAULT_ATTRIBUTE_VALUE, XML_ROLE_FIXED_ATTRIBUTE_VALUE:
			if dtd.keepProcessing {
				result := p.storeAttributeValue(enc, p.declAttributeIsCdata, data, s+enc.minBytesPerChar, next-enc.minBytesPerChar, &dtd.pool, XML_ACCOUNT_NONE)
				if result != XML_ERROR_NONE {
					return next, result
				}
				attVal := dtd.pool.start()
				dtd.pool.finish()
				// ID attributes aren't allowed to have a default
				if !defineAttribute(p.declElementType, p.declAttributeID, p.declAttributeIsCdata, false, attVal, p) {
					return next, XML_ERROR_NO_MEMORY
				}
				if p.attlistDeclHandler != nil && p.declAttributeType != nil {
					if p.declAttributeType[0] == '(' ||
						(p.declAttributeType[0] == 'N' && len(p.declAttributeType) > 1 && p.declAttributeType[1] == 'O') {
						p.declAttributeTypeAcc = append(p.declAttributeTypeAcc, ')')
						p.declAttributeType = p.declAttributeTypeAcc
					}
					setEventEnd(s)
					isreq := 0
					if role == XML_ROLE_FIXED_ATTRIBUTE_VALUE {
						isreq = 1
					}
					p.beforeHandler()
					p.attlistDeclHandler(p.handlerArg, p.declElementType.name, p.declAttributeID.name, p.declAttributeType, attVal, isreq)
					p.afterHandler()
					p.tempPool.discard()
					handleDefault = false
				}
			}

		case XML_ROLE_ENTITY_VALUE:
			if dtd.keepProcessing {
				// This will store the given replacement text in declEntity.textPtr.
				result := p.callStoreEntityValue(enc, data, s+enc.minBytesPerChar, next-enc.minBytesPerChar, XML_ACCOUNT_NONE)
				if result != XML_ERROR_NONE {
					dtd.entityValuePool.discard()
					return next, result
				}
				if p.declEntity != nil {
					p.declEntity.textPtr = dtd.entityValuePool.start()
					p.declEntity.textLen = dtd.entityValuePool.length()
					p.declEntity.scanPtr = 0
					dtd.entityValuePool.finish()
					if p.entityDeclHandler != nil {
						setEventEnd(s)
						isp := 0
						if p.declEntity.isParam {
							isp = 1
						}
						p.beforeHandler()
						p.entityDeclHandler(p.handlerArg, p.declEntity.name, isp, p.declEntity.textPtr, p.curBase, nil, nil, nil)
						p.afterHandler()
						handleDefault = false
					}
				} else {
					dtd.entityValuePool.discard()
				}
			}

		case XML_ROLE_DOCTYPE_SYSTEM_ID:
			p.useForeignDTD = false
			dtd.hasParamEntityRefs = true
			if p.startDoctypeDeclHandler != nil {
				p.doctypeSysid = p.tempPool.storeString(enc, data, s+enc.minBytesPerChar, next-enc.minBytesPerChar)
				if p.doctypeSysid == nil {
					return next, XML_ERROR_NO_MEMORY
				}
				p.tempPool.finish()
				handleDefault = false
			} else {
				// use externalSubsetName to make doctypeSysid non-NULL
				// when no startDoctypeDeclHandler is set
				p.doctypeSysid = externalSubsetName
			}
			if !dtd.standalone &&
				p.paramEntityParsing == XML_PARAM_ENTITY_PARSING_NEVER &&
				p.notStandaloneHandler != nil &&
				p.callNotStandaloneHandler() == 0 {
				return next, XML_ERROR_NOT_STANDALONE
			}
			if p.declEntity == nil {
				p.declEntity = lookupEntity(p, &dtd.paramEntities, externalSubsetName, true)
				if p.declEntity == nil {
					return next, XML_ERROR_NO_MEMORY
				}
				p.declEntity.publicID = nil
			}
			// fall through to ENTITY_SYSTEM_ID handling
			fallthrough
		case XML_ROLE_ENTITY_SYSTEM_ID:
			if dtd.keepProcessing && p.declEntity != nil {
				p.declEntity.systemID = dtd.pool.storeString(enc, data, s+enc.minBytesPerChar, next-enc.minBytesPerChar)
				if p.declEntity.systemID == nil {
					return next, XML_ERROR_NO_MEMORY
				}
				p.declEntity.base = p.curBase
				dtd.pool.finish()
				// Don't suppress the default handler if we fell through from
				// the XML_ROLE_DOCTYPE_SYSTEM_ID case.
				if p.entityDeclHandler != nil && role == XML_ROLE_ENTITY_SYSTEM_ID {
					handleDefault = false
				}
			}

		case XML_ROLE_ENTITY_COMPLETE:
			if dtd.keepProcessing && p.declEntity != nil && p.entityDeclHandler != nil {
				setEventEnd(s)
				isp := 0
				if p.declEntity.isParam {
					isp = 1
				}
				p.beforeHandler()
				p.entityDeclHandler(p.handlerArg, p.declEntity.name, isp, nil, p.declEntity.base, p.declEntity.systemID, p.declEntity.publicID, nil)
				p.afterHandler()
				handleDefault = false
			}

		case XML_ROLE_ENTITY_NOTATION_NAME:
			if dtd.keepProcessing && p.declEntity != nil {
				p.declEntity.notation = dtd.pool.storeString(enc, data, s, next)
				if p.declEntity.notation == nil {
					return next, XML_ERROR_NO_MEMORY
				}
				dtd.pool.finish()
				if p.unparsedEntityDeclHandler != nil {
					setEventEnd(s)
					p.beforeHandler()
					p.unparsedEntityDeclHandler(p.handlerArg, p.declEntity.name, p.declEntity.base, p.declEntity.systemID, p.declEntity.publicID, p.declEntity.notation)
					p.afterHandler()
					handleDefault = false
				} else if p.entityDeclHandler != nil {
					setEventEnd(s)
					p.beforeHandler()
					p.entityDeclHandler(p.handlerArg, p.declEntity.name, 0, nil, p.declEntity.base, p.declEntity.systemID, p.declEntity.publicID, p.declEntity.notation)
					p.afterHandler()
					handleDefault = false
				}
			}

		case XML_ROLE_GENERAL_ENTITY_NAME, XML_ROLE_PARAM_ENTITY_NAME:
			if role == XML_ROLE_GENERAL_ENTITY_NAME && xmlPredefinedEntityName(enc, data, s, next) {
				p.declEntity = nil
				break
			}
			if dtd.keepProcessing {
				name := dtd.pool.storeString(enc, data, s, next)
				if name == nil {
					return next, XML_ERROR_NO_MEMORY
				}
				var table *map[string]*entity
				if role == XML_ROLE_PARAM_ENTITY_NAME {
					table = &dtd.paramEntities
				} else {
					table = &dtd.generalEntities
				}
				_, existed := (*table)[xkey(name)]
				p.declEntity = lookupEntity(p, table, name, true)
				if p.declEntity == nil {
					return next, XML_ERROR_NO_MEMORY
				}
				if existed {
					dtd.pool.discard()
					p.declEntity = nil
				} else {
					dtd.pool.finish()
					p.declEntity.publicID = nil
					p.declEntity.isParam = role == XML_ROLE_PARAM_ENTITY_NAME
					// if we have a parent parser or are reading an internal parameter
					// entity, then the entity declaration is not considered "internal"
					p.declEntity.isInternal = !(p.parentParser != nil || p.openInternalEntities != nil)
					if p.entityDeclHandler != nil {
						handleDefault = false
					}
				}
			} else {
				dtd.pool.discard()
				p.declEntity = nil
			}

		case XML_ROLE_NOTATION_NAME:
			p.declNotationPublicID = nil
			p.declNotationName = nil
			if p.notationDeclHandler != nil {
				p.declNotationName = p.tempPool.storeString(enc, data, s, next)
				if p.declNotationName == nil {
					return next, XML_ERROR_NO_MEMORY
				}
				p.tempPool.finish()
				handleDefault = false
			}

		case XML_ROLE_NOTATION_PUBLIC_ID:
			if ok, bad := xmlIsPublicID(enc, data, s, next); !ok {
				setEvent(bad)
				return next, XML_ERROR_PUBLICID
			}
			if p.declNotationName != nil { // means notationDeclHandler != NULL
				tem := p.tempPool.storeString(enc, data, s+enc.minBytesPerChar, next-enc.minBytesPerChar)
				if tem == nil {
					return next, XML_ERROR_NO_MEMORY
				}
				tem = normalizePublicID(tem)
				p.declNotationPublicID = tem
				p.tempPool.finish()
				handleDefault = false
			}

		case XML_ROLE_NOTATION_SYSTEM_ID:
			if p.declNotationName != nil && p.notationDeclHandler != nil {
				systemID := p.tempPool.storeString(enc, data, s+enc.minBytesPerChar, next-enc.minBytesPerChar)
				if systemID == nil {
					return next, XML_ERROR_NO_MEMORY
				}
				setEventEnd(s)
				p.beforeHandler()
				p.notationDeclHandler(p.handlerArg, p.declNotationName, p.curBase, systemID, p.declNotationPublicID)
				p.afterHandler()
				handleDefault = false
			}
			p.tempPool.discard()

		case XML_ROLE_NOTATION_NO_SYSTEM_ID:
			if p.declNotationPublicID != nil && p.notationDeclHandler != nil {
				setEventEnd(s)
				p.beforeHandler()
				p.notationDeclHandler(p.handlerArg, p.declNotationName, p.curBase, nil, p.declNotationPublicID)
				p.afterHandler()
				handleDefault = false
			}
			p.tempPool.discard()

		case XML_ROLE_ERROR:
			switch tok {
			case XML_TOK_PARAM_ENTITY_REF:
				// PE references in internal subset are
				// not allowed within declarations.
				return next, XML_ERROR_PARAM_ENTITY_REF
			case XML_TOK_XML_DECL:
				return next, XML_ERROR_MISPLACED_XML_PI
			default:
				return next, XML_ERROR_SYNTAX
			}

		case XML_ROLE_IGNORE_SECT:
			if p.defaultHandler != nil {
				p.reportDefault(enc, data, s, next)
			}
			handleDefault = false
			result, newNext, done := doIgnoreSection(p, enc, data, next, end, haveMore)
			if result != XML_ERROR_NONE {
				return next, result
			}
			if !done {
				p.processor = ignoreSectionProcessor
				return next, result
			}
			next = newNext

		case XML_ROLE_GROUP_OPEN:
			if uint(p.prologState.level) >= p.groupSize {
				if p.groupSize != 0 {
					p.groupSize *= 2
					nc := make([]byte, p.groupSize)
					copy(nc, p.groupConnector)
					p.groupConnector = nc
					if dtd.scaffIndex != nil {
						ni := make([]int, p.groupSize)
						copy(ni, dtd.scaffIndex)
						dtd.scaffIndex = ni
					}
				} else {
					p.groupSize = 32
					p.groupConnector = make([]byte, p.groupSize)
				}
			}
			p.groupConnector[p.prologState.level] = 0
			if dtd.in_eldecl {
				myindex := nextScaffoldPart(p)
				if myindex < 0 {
					return next, XML_ERROR_NO_MEMORY
				}
				dtd.scaffIndex[dtd.scaffLevel] = myindex
				dtd.scaffLevel++
				dtd.scaffold[myindex].typ = XML_CTYPE_SEQ
				if p.elementDeclHandler != nil {
					handleDefault = false
				}
			}

		case XML_ROLE_GROUP_SEQUENCE:
			if p.groupConnector[p.prologState.level] == '|' {
				return next, XML_ERROR_SYNTAX
			}
			p.groupConnector[p.prologState.level] = ','
			if dtd.in_eldecl && p.elementDeclHandler != nil {
				handleDefault = false
			}

		case XML_ROLE_GROUP_CHOICE:
			if p.groupConnector[p.prologState.level] == ',' {
				return next, XML_ERROR_SYNTAX
			}
			if dtd.in_eldecl &&
				p.groupConnector[p.prologState.level] == 0 &&
				dtd.scaffold[dtd.scaffIndex[dtd.scaffLevel-1]].typ != XML_CTYPE_MIXED {
				dtd.scaffold[dtd.scaffIndex[dtd.scaffLevel-1]].typ = XML_CTYPE_CHOICE
				if p.elementDeclHandler != nil {
					handleDefault = false
				}
			}
			p.groupConnector[p.prologState.level] = '|'

		case XML_ROLE_PARAM_ENTITY_REF, XML_ROLE_INNER_PARAM_ENTITY_REF:
			dtd.hasParamEntityRefs = true
			if p.paramEntityParsing == XML_PARAM_ENTITY_PARSING_NEVER {
				dtd.keepProcessing = dtd.standalone
			} else {
				name := dtd.pool.storeString(enc, data, s+enc.minBytesPerChar, next-enc.minBytesPerChar)
				if name == nil {
					return next, XML_ERROR_NO_MEMORY
				}
				ent := dtd.paramEntities[xkey(name)]
				dtd.pool.discard()
				// first, determine if a check for an existing declaration is needed;
				// if yes, check that the entity exists, and that it is internal,
				// otherwise call the skipped entity handler
				if p.prologState.documentEntity &&
					map[bool]bool{true: p.openInternalEntities == nil, false: !dtd.hasParamEntityRefs}[dtd.standalone] {
					if ent == nil {
						return next, XML_ERROR_UNDEFINED_ENTITY
					} else if !ent.isInternal {
						return next, XML_ERROR_ENTITY_DECLARED_IN_PE
					}
				} else if ent == nil {
					dtd.keepProcessing = dtd.standalone
					// cannot report skipped entities in declarations
					if role == XML_ROLE_PARAM_ENTITY_REF && p.skippedEntityHandler != nil {
						p.beforeHandler()
						p.skippedEntityHandler(p.handlerArg, name, 1)
						p.afterHandler()
						handleDefault = false
					}
					break
				}
				if ent.open {
					return next, XML_ERROR_RECURSIVE_ENTITY_REF
				}
				if ent.textPtr != nil {
					betweenDecl := role == XML_ROLE_PARAM_ENTITY_REF
					if result := processEntity(p, ent, betweenDecl, entityInternal); result != XML_ERROR_NONE {
						return next, result
					}
					handleDefault = false
					break
				}
				if p.externalEntityRefHandler != nil {
					dtd.paramEntityRead = false
					ent.open = true
					entityTrackingOnOpen(p, ent)
					if p.callExternalEntityRefHandler(nil, ent.base, ent.systemID, ent.publicID) == 0 {
						entityTrackingOnClose(p, ent)
						ent.open = false
						return next, XML_ERROR_EXTERNAL_ENTITY_HANDLING
					}
					entityTrackingOnClose(p, ent)
					ent.open = false
					handleDefault = false
					if !dtd.paramEntityRead {
						dtd.keepProcessing = dtd.standalone
						break
					}
				} else {
					dtd.keepProcessing = dtd.standalone
					break
				}
			}
			if !dtd.standalone && p.notStandaloneHandler != nil && p.callNotStandaloneHandler() == 0 {
				return next, XML_ERROR_NOT_STANDALONE
			}

		// Element declaration stuff

		case XML_ROLE_ELEMENT_NAME:
			if p.elementDeclHandler != nil {
				p.declElementType = getElementType(p, enc, data, s, next)
				if p.declElementType == nil {
					return next, XML_ERROR_NO_MEMORY
				}
				dtd.scaffLevel = 0
				dtd.scaffCount = 0
				dtd.in_eldecl = true
				handleDefault = false
			}

		case XML_ROLE_CONTENT_ANY, XML_ROLE_CONTENT_EMPTY:
			if dtd.in_eldecl {
				if p.elementDeclHandler != nil {
					content := &XMLContent{}
					content.Quant = XML_CQUANT_NONE
					if role == XML_ROLE_CONTENT_ANY {
						content.Type = XML_CTYPE_ANY
					} else {
						content.Type = XML_CTYPE_EMPTY
					}
					setEventEnd(s)
					p.beforeHandler()
					p.elementDeclHandler(p.handlerArg, p.declElementType.name, content)
					p.afterHandler()
					handleDefault = false
				}
				dtd.in_eldecl = false
			}

		case XML_ROLE_CONTENT_PCDATA:
			if dtd.in_eldecl {
				dtd.scaffold[dtd.scaffIndex[dtd.scaffLevel-1]].typ = XML_CTYPE_MIXED
				if p.elementDeclHandler != nil {
					handleDefault = false
				}
			}

		case XML_ROLE_CONTENT_ELEMENT, XML_ROLE_CONTENT_ELEMENT_OPT, XML_ROLE_CONTENT_ELEMENT_REP, XML_ROLE_CONTENT_ELEMENT_PLUS:
			switch role {
			case XML_ROLE_CONTENT_ELEMENT_OPT:
				quant = XML_CQUANT_OPT
			case XML_ROLE_CONTENT_ELEMENT_REP:
				quant = XML_CQUANT_REP
			case XML_ROLE_CONTENT_ELEMENT_PLUS:
				quant = XML_CQUANT_PLUS
			default:
				quant = XML_CQUANT_NONE
			}
			if dtd.in_eldecl {
				nxt := next
				if quant != XML_CQUANT_NONE {
					nxt = next - enc.minBytesPerChar
				}
				myindex := nextScaffoldPart(p)
				if myindex < 0 {
					return next, XML_ERROR_NO_MEMORY
				}
				dtd.scaffold[myindex].typ = XML_CTYPE_NAME
				dtd.scaffold[myindex].quant = quant
				el := getElementType(p, enc, data, s, nxt)
				if el == nil {
					return next, XML_ERROR_NO_MEMORY
				}
				dtd.scaffold[myindex].name = el.name
				dtd.contentStringLen += uint(len(el.name)) + 1
				if p.elementDeclHandler != nil {
					handleDefault = false
				}
			}

		case XML_ROLE_GROUP_CLOSE, XML_ROLE_GROUP_CLOSE_OPT, XML_ROLE_GROUP_CLOSE_REP, XML_ROLE_GROUP_CLOSE_PLUS:
			switch role {
			case XML_ROLE_GROUP_CLOSE_OPT:
				quant = XML_CQUANT_OPT
			case XML_ROLE_GROUP_CLOSE_REP:
				quant = XML_CQUANT_REP
			case XML_ROLE_GROUP_CLOSE_PLUS:
				quant = XML_CQUANT_PLUS
			default:
				quant = XML_CQUANT_NONE
			}
			if dtd.in_eldecl {
				if p.elementDeclHandler != nil {
					handleDefault = false
				}
				dtd.scaffLevel--
				dtd.scaffold[dtd.scaffIndex[dtd.scaffLevel]].quant = quant
				if dtd.scaffLevel == 0 {
					if !handleDefault {
						model := buildModel(p)
						if model == nil {
							return next, XML_ERROR_NO_MEMORY
						}
						setEventEnd(s)
						p.beforeHandler()
						p.elementDeclHandler(p.handlerArg, p.declElementType.name, model)
						p.afterHandler()
					}
					dtd.in_eldecl = false
					dtd.contentStringLen = 0
				}
			}

		case XML_ROLE_PI:
			if !p.reportProcessingInstruction(enc, data, s, next) {
				return next, XML_ERROR_NO_MEMORY
			}
			handleDefault = false

		case XML_ROLE_COMMENT:
			if !p.reportComment(enc, data, s, next) {
				return next, XML_ERROR_NO_MEMORY
			}
			handleDefault = false

		case XML_ROLE_NONE:
			if tok == XML_TOK_BOM {
				handleDefault = false
			}

		case XML_ROLE_DOCTYPE_NONE:
			if p.startDoctypeDeclHandler != nil {
				handleDefault = false
			}

		case XML_ROLE_ENTITY_NONE:
			if dtd.keepProcessing && p.entityDeclHandler != nil {
				handleDefault = false
			}

		case XML_ROLE_NOTATION_NONE:
			if p.notationDeclHandler != nil {
				handleDefault = false
			}

		case XML_ROLE_ATTLIST_NONE:
			if dtd.keepProcessing && p.attlistDeclHandler != nil {
				handleDefault = false
			}

		case XML_ROLE_ELEMENT_NONE:
			if p.elementDeclHandler != nil {
				handleDefault = false
			}
		} // end of big switch

		if handleDefault && p.defaultHandler != nil {
			p.reportDefault(enc, data, s, next)
		}

		switch p.parsingStatus.parsing {
		case XML_SUSPENDED:
			return next, XML_ERROR_NONE
		case XML_FINISHED:
			return next, XML_ERROR_ABORTED
		case XML_PARSING:
			if p.reenter {
				return next, XML_ERROR_NONE
			}
			fallthrough
		default:
			s = next
			tok, next = xmlTok(enc, XML_PROLOG_STATE, data, s, end)
		}
	}
}

// Go translation of xmlparse.c's attribute normalization, namespace binding
// and expanded-name logic. See COPYING.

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

import (
	"bytes"
	"hash/maphash"
	"strings"
)

func lookupPrefix(p *Parser, name xmlString) *prefixT {
	if name == nil {
		return nil
	}
	key := xkey(name)
	if pre := p.dtd.prefixes[key]; pre != nil {
		return pre
	}
	if !p.dtd.owner.trackAlloc(prefixAllocSize + mallocHeader) {
		return nil
	}
	pre := &prefixT{name: xdup(name)}
	p.dtd.prefixes[key] = pre
	return pre
}

func setElementTypePrefix(p *Parser, elementType *elementType) bool {
	name := elementType.name
	for i, c := range name {
		if c == ':' {
			elementType.prefix = lookupPrefix(p, name[:i])
			return elementType.prefix != nil
		}
	}
	return true
}

func getAttributeID(p *Parser, enc *encoding, data []byte, start, end int) *attributeID {
	name := p.dtd.pool.storeString(enc, data, start, end)
	if name == nil {
		return nil
	}
	if id := p.dtd.attributeIDs[string(name)]; id != nil {
		p.dtd.pool.undoFinish()
		return id
	}
	key := xkey(name)
	if !p.dtd.owner.trackAlloc(attributeIDAllocSize + mallocHeader) {
		return nil
	}
	id := &attributeID{name: xdup(name)}
	p.dtd.attributeIDs[key] = id
	if p.ns {
		if strings.HasPrefix(key, "xmlns") && (len(key) == 5 || key[5] == ':') {
			if len(key) == 5 {
				id.prefix = &p.dtd.defaultPrefix
			} else {
				id.prefix = lookupPrefix(p, xmlString(key[6:]))
			}
			id.xmlns = true
		} else if i := strings.IndexByte(key, ':'); i >= 0 {
			id.prefix = lookupPrefix(p, xmlString(key[:i]))
		}
	}
	return id
}

func isRFC3986URIChar(c byte) bool {
	if 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' {
		return true
	}
	switch c {
	case '%', '-', '.', '_', '~', ':', '/', '?', '#', '[', ']', '@', '!', '$', '&', '\'', '(', ')', '*', '+', ',', ';', '=':
		return true
	}
	return false
}

func (p *Parser) addBinding(prefix *prefixT, attID *attributeID, uri xmlString, bindingsPtr **binding) XMLError {
	const xmlNamespace = "http://www.w3.org/XML/1998/namespace"
	const xmlnsNamespace = "http://www.w3.org/2000/xmlns/"
	mustBeXML := false
	if len(uri) == 0 && prefix.name != nil {
		return XML_ERROR_UNDECLARING_PREFIX
	}
	pn := xkey(prefix.name)
	if strings.HasPrefix(pn, "xml") {
		if pn == "xmlns" {
			return XML_ERROR_RESERVED_PREFIX_XMLNS
		}
		if pn == "xml" {
			mustBeXML = true
		}
	}
	for _, c := range uri {
		if p.ns && c == p.namespaceSeparator && !isRFC3986URIChar(c) {
			return XML_ERROR_SYNTAX
		}
	}
	isXML := string(uri) == xmlNamespace
	isXMLNS := string(uri) == xmlnsNamespace
	if mustBeXML != isXML {
		if mustBeXML {
			return XML_ERROR_RESERVED_PREFIX_XML
		}
		return XML_ERROR_RESERVED_NAMESPACE_URI
	}
	if isXMLNS {
		return XML_ERROR_RESERVED_NAMESPACE_URI
	}

	l := len(uri)
	if p.namespaceSeparator != 0 {
		l++
	}
	var b *binding
	if p.freeBindingList != nil {
		b = p.freeBindingList
		if l > b.uriAlloc {
			if !p.trackAlloc(l + expandSpare - b.uriAlloc) {
				return XML_ERROR_NO_MEMORY
			}
			b.uriAlloc = l + expandSpare
			b.uri = make([]byte, l, b.uriAlloc)
		}
		p.freeBindingList = b.nextTagBinding
	} else {
		if !p.trackAlloc(bindingAllocSize + l + expandSpare + 2*mallocHeader) {
			return XML_ERROR_NO_MEMORY
		}
		b = &binding{uri: make([]byte, l, l+expandSpare), uriAlloc: l + expandSpare}
	}
	b.uri = b.uri[:l]
	copy(b.uri, uri)
	b.uriLen = l
	if p.namespaceSeparator != 0 {
		b.uri[l-1] = p.namespaceSeparator
	}
	b.prefix = prefix
	b.attID = attID
	b.prevPrefixBinding = prefix.binding
	if len(uri) == 0 && prefix == &p.dtd.defaultPrefix {
		prefix.binding = nil
	} else {
		prefix.binding = b
	}
	b.nextTagBinding = *bindingsPtr
	*bindingsPtr = b
	if attID != nil && p.startNamespaceDeclHandler != nil {
		var reportURI xmlString
		if prefix.binding != nil {
			reportURI = uri
		}
		p.beforeHandler()
		p.startNamespaceDeclHandler(p.handlerArg, prefix.name, reportURI)
		p.afterHandler()
	}
	return XML_ERROR_NONE
}

func (p *Parser) storeAttributeValue(enc *encoding, isCdata bool, data []byte, ptr, end int, pool *stringPool, account xmlAccount) XMLError {
	next := ptr
	var result XMLError
	for {
		if p.openAttributeEntities == nil {
			next, result = p.appendAttributeValue(enc, isCdata, data, next, end, pool, account)
		} else {
			openEntity := p.openAttributeEntities
			ent := openEntity.entity
			textStart := ent.processed
			textEnd := ent.textLen
			nextInEntity := textStart
			if ent.hasMore {
				nextInEntity, result = p.appendAttributeValue(p.internalEncoding, isCdata, ent.textPtr, textStart, textEnd, pool, XML_ACCOUNT_ENTITY_EXPANSION)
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
			p.openAttributeEntities = p.openAttributeEntities.next
			openEntity.next = p.freeAttributeEntities
			p.freeAttributeEntities = openEntity
		}
		if result != XML_ERROR_NONE || (p.openAttributeEntities == nil && end == next) {
			break
		}
	}
	if result != XML_ERROR_NONE {
		return result
	}
	if !isCdata && pool.length() != 0 && pool.lastChar() == 0x20 {
		pool.chop()
	}
	return XML_ERROR_NONE
}

func (p *Parser) appendAttributeValue(enc *encoding, isCdata bool, data []byte, ptr, end int, pool *stringPool, account xmlAccount) (int, XMLError) {
	dtd := p.dtd
	for {
		next := ptr
		tok, nextTok := xmlLiteralTok(enc, XML_ATTRIBUTE_VALUE_LITERAL, data, ptr, end)
		if nextTok >= 0 {
			next = nextTok
		}
		if !accountingDiffTolerated(p, tok, next-ptr, account) {
			return next, XML_ERROR_AMPLIFICATION_LIMIT_BREACH
		}
		switch tok {
		case XML_TOK_NONE:
			return next, XML_ERROR_NONE
		case XML_TOK_INVALID:
			if enc == p.encoding {
				p.eventPtr = next
			}
			return next, XML_ERROR_INVALID_TOKEN
		case XML_TOK_PARTIAL:
			if enc == p.encoding {
				p.eventPtr = ptr
			}
			return next, XML_ERROR_INVALID_TOKEN
		case XML_TOK_CHAR_REF:
			n := charRefNumber(enc, data, ptr)
			if n < 0 {
				if enc == p.encoding {
					p.eventPtr = ptr
				}
				return next, XML_ERROR_BAD_CHAR_REF
			}
			if !isCdata && n == 0x20 && (pool.length() == 0 || pool.lastChar() == 0x20) {
				break
			}
			var buf [4]byte
			n = xmlUTF8Encode(n, buf[:])
			if !pool.appendBytes(buf[:n]) {
				return next, XML_ERROR_NO_MEMORY
			}
		case XML_TOK_DATA_CHARS:
			if !pool.append(enc, data, ptr, next) {
				return next, XML_ERROR_NO_MEMORY
			}
		case XML_TOK_TRAILING_CR:
			next = ptr + enc.minBytesPerChar
			fallthrough
		case XML_TOK_ATTRIBUTE_VALUE_S, XML_TOK_DATA_NEWLINE:
			if !isCdata && (pool.length() == 0 || pool.lastChar() == 0x20) {
				break
			}
			if !pool.appendChar(0x20) {
				return next, XML_ERROR_NO_MEMORY
			}
		case XML_TOK_ENTITY_REF:
			ch := predefinedEntityChar(enc, data, ptr+enc.minBytesPerChar, next-enc.minBytesPerChar)
			if ch != 0 {
				// We are replacing 4-6 characters of the input with 1, so there
				// is no amplification: C records it without protection, and
				// ignores the result.
				accountingDiffTolerated(p, tok, 1, XML_ACCOUNT_ENTITY_EXPANSION)
				if !pool.appendChar(ch) {
					return next, XML_ERROR_NO_MEMORY
				}
				break
			}
			name := p.temp2Pool.storeString(enc, data, ptr+enc.minBytesPerChar, next-enc.minBytesPerChar)
			if name == nil {
				return next, XML_ERROR_NO_MEMORY
			}
			ent := dtd.generalEntities[xkey(name)]
			p.temp2Pool.undoFinish()
			// First, determine if a check for an existing declaration is needed;
			// if yes, check that the entity exists, and that it is internal.
			checkEntityDecl := false
			if pool == &dtd.pool {
				if !p.prologState.documentEntity {
					checkEntityDecl = false
				} else if dtd.standalone {
					checkEntityDecl = p.openInternalEntities == nil
				} else {
					checkEntityDecl = !dtd.hasParamEntityRefs
				}
			} else {
				checkEntityDecl = !dtd.hasParamEntityRefs || dtd.standalone
			}
			if checkEntityDecl {
				if ent == nil {
					return next, XML_ERROR_UNDEFINED_ENTITY
				} else if !ent.isInternal {
					return next, XML_ERROR_ENTITY_DECLARED_IN_PE
				}
			} else if ent == nil {
				break
			}
			if ent != nil {
				if ent.open {
					if enc == p.encoding {
						p.eventPtr = ptr
					}
					return next, XML_ERROR_RECURSIVE_ENTITY_REF
				}
				if ent.notation != nil {
					if enc == p.encoding {
						p.eventPtr = ptr
					}
					return next, XML_ERROR_BINARY_ENTITY_REF
				}
				if ent.textPtr == nil {
					if enc == p.encoding {
						p.eventPtr = ptr
					}
					return next, XML_ERROR_ATTRIBUTE_EXTERNAL_ENTITY_REF
				}
				result := processEntity(p, ent, false, entityAttribute)
				return next, result
			}
		default:
			if enc == p.encoding {
				p.eventPtr = ptr
			}
			return next, XML_ERROR_UNEXPECTED_STATE
		}
		ptr = next
	}
}

func newElementType(name xmlString) *elementType {
	return &elementType{name: name, defaultAttsMap: make(map[string]int)}
}

func (p *Parser) storeAtts(enc *encoding, data []byte, attStr int, tagNamePtr *tagName, bindingsPtr **binding, account xmlAccount) XMLError {
	dtd := p.dtd
	elementType := dtd.elementTypes[string(tagNamePtr.str)]
	if elementType == nil {
		name := dtd.pool.copyString(tagNamePtr.str)
		if name == nil || !dtd.owner.trackAlloc(elementTypeAllocSize+mallocHeader) {
			return XML_ERROR_NO_MEMORY
		}
		et := newElementType(name)
		elementType = et
		dtd.elementTypes[xkey(name)] = elementType
		if p.ns && !setElementTypePrefix(p, elementType) {
			return XML_ERROR_NO_MEMORY
		}
	}
	nDefaultAtts := elementType.nDefaultAtts
	if nDefaultAtts > 16 && p.addWork(nDefaultAtts) {
		return XML_ERROR_ABORTED
	}
	n := getAtts(enc, data, attStr, p.attsSize, p.atts)
	if n+nDefaultAtts > p.attsSize {
		oldAttsSize := p.attsSize
		p.attsSize = n + nDefaultAtts + initAttsSize
		if !p.trackAlloc((p.attsSize - oldAttsSize) * attributeAllocSize) {
			p.attsSize = oldAttsSize
			return XML_ERROR_NO_MEMORY
		}
		p.atts = make([]xmlAttribute, p.attsSize)
		if n > 0 {
			getAtts(enc, data, attStr, n, p.atts)
		}
	}
	if len(p.appAtts) < 2*(n+nDefaultAtts)+1 {
		p.appAtts = make([]xmlString, 2*(n+nDefaultAtts)+1)
		p.appAttIDs = make([]*attributeID, len(p.appAtts))
	}
	attIndex := 0
	nPrefixes := 0
	for i := 0; i < n; i++ {
		curr := &p.atts[i]
		attID := getAttributeID(p, enc, data, curr.name, curr.name+nameLength(enc, data, curr.name))
		if attID == nil {
			return XML_ERROR_NO_MEMORY
		}
		if attID.specified != 0 {
			if enc == p.encoding {
				p.eventPtr = curr.name
			}
			return XML_ERROR_DUPLICATE_ATTRIBUTE
		}
		attID.specified = 1
		p.appAtts[attIndex] = attID.name
		p.appAttIDs[attIndex] = attID
		attIndex++
		if !curr.normalized {
			isCdata := true
			if attID.maybeTokenized {
				if attIndex, found := elementType.defaultAttsMap[xkey(attID.name)]; found {
					isCdata = elementType.defaultAtts[attIndex].isCdata
				}
			}
			result := p.storeAttributeValue(enc, isCdata, data, curr.valuePtr, curr.valueEnd, &p.tempPool, account)
			if result != XML_ERROR_NONE {
				return result
			}
			p.appAtts[attIndex] = p.tempPool.finish()
		} else {
			p.appAtts[attIndex] = p.tempPool.storeString(enc, data, curr.valuePtr, curr.valueEnd)
			if p.appAtts[attIndex] == nil {
				return XML_ERROR_NO_MEMORY
			}
		}
		if attID.prefix != nil {
			if attID.xmlns {
				result := p.addBinding(attID.prefix, attID, p.appAtts[attIndex], bindingsPtr)
				if result != XML_ERROR_NONE {
					return result
				}
				attIndex--
			} else {
				attIndex++
				nPrefixes++
				attID.specified = 2
			}
		} else {
			attIndex++
		}
	}

	p.nSpecifiedAtts = attIndex
	p.idAttIndex = -1
	if elementType.idAtt != nil && elementType.idAtt.specified != 0 {
		for i := 0; i < attIndex; i += 2 {
			if xkey(p.appAtts[i]) == xkey(elementType.idAtt.name) {
				p.idAttIndex = i
				break
			}
		}
	}

	for i := 0; i < nDefaultAtts; i++ {
		da := &elementType.defaultAtts[i]
		if da.id.specified == 0 && da.value != nil {
			if da.id.prefix != nil {
				if da.id.xmlns {
					if result := p.addBinding(da.id.prefix, da.id, da.value, bindingsPtr); result != XML_ERROR_NONE {
						return result
					}
				} else {
					da.id.specified = 2
					nPrefixes++
					p.appAtts[attIndex] = da.id.name
					p.appAttIDs[attIndex] = da.id
					attIndex++
					p.appAtts[attIndex] = da.value
					attIndex++
				}
			} else {
				da.id.specified = 1
				p.appAtts[attIndex] = da.id.name
				p.appAttIDs[attIndex] = da.id
				attIndex++
				p.appAtts[attIndex] = da.value
				attIndex++
			}
		}
	}
	if attIndex < len(p.appAtts) {
		p.appAtts[attIndex] = nil
	}

	i := 0
	if nPrefixes != 0 {
		// C's m_nsAtts, the hash table of the expanded names.
		if p.nsAttsPower == 0 || nPrefixes>>(p.nsAttsPower-1) != 0 {
			oldSize := 0
			if p.nsAttsPower != 0 {
				oldSize = 1 << p.nsAttsPower
			}
			power := p.nsAttsPower
			for nPrefixes>>power != 0 {
				power++
			}
			power = max(power+1, 3)
			if !p.trackAlloc((1<<power - oldSize) * nsAttAllocSize) {
				return XML_ERROR_NO_MEMORY
			}
			p.nsAttsPower = power
		}
		seed := maphash.MakeSeed()
		seen := make(map[uint64]xmlString, nPrefixes)
		for ; i < attIndex; i += 2 {
			s := p.appAtts[i]
			id := p.appAttIDs[i]
			if id.specified != 2 {
				id.specified = 0
				continue
			}
			id.specified = 0
			if id.prefix == nil {
				return XML_ERROR_NO_MEMORY
			}
			b := id.prefix.binding
			if b == nil {
				return XML_ERROR_UNBOUND_PREFIX
			}
			local := s[bytes.IndexByte(s, ':')+1:]
			if !p.tempPool.appendBytes(b.uri) || !p.tempPool.appendBytes(local) {
				return XML_ERROR_NO_MEMORY
			}
			// The names in seen can have the prefix behind the name.
			core := p.tempPool.active
			hash := maphash.Bytes(seed, core)
			for {
				other, found := seen[hash]
				if !found {
					break
				}
				if bytes.HasPrefix(other, core) && (len(other) == len(core) ||
					p.nsTriplets && p.namespaceSeparator != 0 && other[len(core)] == p.namespaceSeparator) {
					return XML_ERROR_DUPLICATE_ATTRIBUTE
				}
				hash++
			}
			if p.nsTriplets && p.namespaceSeparator != 0 {
				if !p.tempPool.appendChar(p.namespaceSeparator) || !p.tempPool.appendBytes(id.prefix.name) {
					return XML_ERROR_NO_MEMORY
				}
			}
			p.appAtts[i] = p.tempPool.finish()
			seen[hash] = p.appAtts[i]
			nPrefixes--
			if nPrefixes == 0 {
				i += 2
				break
			}
		}
	}
	for ; i < attIndex; i += 2 {
		p.appAttIDs[i].specified = 0
	}
	for binding := *bindingsPtr; binding != nil; binding = binding.nextTagBinding {
		if binding.attID != nil {
			binding.attID.specified = 0
		}
	}

	if !p.ns {
		return XML_ERROR_NONE
	}
	var binding *binding
	var localPart xmlString
	if elementType.prefix != nil {
		binding = elementType.prefix.binding
		if binding == nil {
			return XML_ERROR_UNBOUND_PREFIX
		}
		full := xkey(tagNamePtr.str)
		if idx := strings.IndexByte(full, ':'); idx >= 0 {
			localPart = xmlString(full[idx+1:])
		} else {
			localPart = tagNamePtr.str
		}
	} else if dtd.defaultPrefix.binding != nil {
		binding = dtd.defaultPrefix.binding
		localPart = tagNamePtr.str
	} else {
		return XML_ERROR_NONE
	}
	tagNamePtr.localPart = localPart
	tagNamePtr.uriLen = binding.uriLen
	tagNamePtr.prefix = binding.prefix.name
	tagNamePtr.prefixLen = 0
	// orochi: after a NUL separator, C's string ends before the prefix.
	if p.nsTriplets && p.namespaceSeparator != 0 && binding.prefix.name != nil {
		tagNamePtr.prefixLen = len(binding.prefix.name) + 1
	}
	// The name is in the buffer of the namespace URI, which the open elements
	// of the namespace share: the end tag writes its name again.
	totalLen := binding.uriLen + len(localPart) + 1 + tagNamePtr.prefixLen
	if totalLen > binding.uriAlloc {
		if !p.trackAlloc(totalLen + expandSpare + mallocHeader) {
			return XML_ERROR_NO_MEMORY
		}
		old := binding.uri[:binding.uriAlloc]
		uri := make([]byte, totalLen+expandSpare)
		copy(uri, binding.uri)
		for tg := p.tagStack; tg != nil; tg = tg.parent {
			if len(tg.name.str) != 0 && &tg.name.str[0] == &old[0] {
				tg.name.str = uri[:len(tg.name.str)]
			}
		}
		p.trackFree(binding.uriAlloc + mallocHeader)
		binding.uri = uri[:binding.uriLen]
		binding.uriAlloc = totalLen + expandSpare
	}
	expanded := append(binding.uri, localPart...)
	if tagNamePtr.prefixLen != 0 {
		expanded = append(expanded, p.namespaceSeparator)
		expanded = append(expanded, binding.prefix.name...)
	}
	tagNamePtr.str = xmlString(expanded)
	return XML_ERROR_NONE
}

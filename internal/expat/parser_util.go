// Small helpers translated from xmlparse.c: accounting, reporting and entity
// expansion bookkeeping. See COPYING.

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

func accountingGetCurrentAmplification(root *Parser) float32 {
	const lenOfShortestInclude = uint64(len("<!ENTITY a SYSTEM 'b'>"))
	out := root.accounting.countBytesDirect + root.accounting.countBytesIndirect
	// C divides two floats, each converted from the counter: float32
	// arithmetic, which loses the low bits of large counters.
	if root.accounting.countBytesDirect != 0 {
		return float32(out) / float32(root.accounting.countBytesDirect)
	}
	return float32(lenOfShortestInclude+root.accounting.countBytesIndirect) / float32(lenOfShortestInclude)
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
	out := root.accounting.countBytesDirect + root.accounting.countBytesIndirect
	amp := accountingGetCurrentAmplification(root)
	return out < root.accounting.activationThresholdBytes || amp <= root.accounting.maximumAmplificationFactor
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
	p.processingInstructionHandler(p.handlerArg, target, d)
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
	p.commentHandler(p.handlerArg, d)
	return true
}

func (p *Parser) reportDefault(enc *encoding, data []byte, start, end int) {
	if p.defaultHandler == nil {
		return
	}
	if !enc.isUtf8 {
		// C's do-while: the handler is called at least once, and the
		// event's start moves to the end of what it was given even after
		// the last piece, unlike the character data handler's loops.
		for {
			from, to, res := enc.utf8Convert(data, start, end, p.dataBuf, 0)
			p.setEventEndPtr(enc, from)
			p.defaultHandler(p.handlerArg, p.dataBuf[:to])
			start = from
			p.setEventPtr(enc, start)
			if res == XML_CONVERT_COMPLETED || res == XML_CONVERT_INPUT_INCOMPLETE {
				break
			}
		}
	} else {
		p.defaultHandler(p.handlerArg, data[start:end])
	}
}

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

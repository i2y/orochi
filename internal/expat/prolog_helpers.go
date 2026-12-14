// Supporting helpers for doProlog: entity table lookup, public-id validation
// and IGNORE-section processing.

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
	if !p.trackAlloc(64) {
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

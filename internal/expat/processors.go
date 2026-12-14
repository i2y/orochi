// Go translation of xmlparse.c's encoding initialization, XML declaration
// processing, processor bootstrap functions and epilog processor.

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
		if p.unknownEncodingHandler(p.unknownEncodingHandlerData, encodingName, info) != 0 {
			enc := xmlInitUnknownEncoding(info.Map, info.Convert, info.Data, p.ns)
			if enc != nil {
				p.unknownEncodingMem = enc
				p.unknownEncodingData = info.Data
				p.unknownEncodingRelease = info.Release
				p.encoding = enc
				return XML_ERROR_NONE
			}
		}
		if info.Release != nil {
			info.Release(info.Data)
		}
	}
	return XML_ERROR_UNKNOWN_ENCODING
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
		p.xmlDeclHandler(p.handlerArg, storedVersion, storedEncName, standalone)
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
			return end, err
		} else if tok == XML_TOK_XML_DECL {
			if result := processXmlDecl(p, false, data, start, next); result != XML_ERROR_NONE {
				return next, result
			}
			if p.parsingStatus.parsing == XML_FINISHED {
				return next, XML_ERROR_ABORTED
			}
			p.processor = entityValueProcessor
			return entityValueProcessor(p, data, next, end)
		} else if tok == XML_TOK_BOM {
			if !accountingDiffTolerated(p, tok, next-s, XML_ACCOUNT_DIRECT) {
				return next, XML_ERROR_AMPLIFICATION_LIMIT_BREACH
			}
			s = next
		} else if tok == XML_TOK_INSTANCE_START {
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
			return end, err
		} else if tok == XML_TOK_INSTANCE_START {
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

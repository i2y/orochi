// Public configuration and accessor API of the expat translation, matching
// xmlparse.c's XML_* functions. Handlers are set through these methods rather
// than expat's setter-per-handler split so that the Go surface stays compact.

package expat

func (p *Parser) SetUserData(userData any) {
	if p.handlerArg == p.userData {
		p.handlerArg = userData
	}
	p.userData = userData
}

func (p *Parser) GetUserData() any { return p.userData }

func (p *Parser) UseParserAsHandlerArg() {
	p.handlerArg = p
}

func (p *Parser) SetElementHandler(start startElementHandler, end endElementHandler) {
	p.startElementHandler = start
	p.endElementHandler = end
}

func (p *Parser) SetStartElementHandler(h startElementHandler) { p.startElementHandler = h }
func (p *Parser) SetEndElementHandler(h endElementHandler)     { p.endElementHandler = h }
func (p *Parser) SetCharacterDataHandler(h characterDataHandler) {
	p.characterDataHandler = h
}
func (p *Parser) SetProcessingInstructionHandler(h processingInstructionHandler) {
	p.processingInstructionHandler = h
}
func (p *Parser) SetCommentHandler(h commentHandler) { p.commentHandler = h }
func (p *Parser) SetCdataSectionHandler(start startCdataSectionHandler, end endCdataSectionHandler) {
	p.startCdataSectionHandler = start
	p.endCdataSectionHandler = end
}
func (p *Parser) SetStartCdataSectionHandler(h startCdataSectionHandler) {
	p.startCdataSectionHandler = h
}
func (p *Parser) SetEndCdataSectionHandler(h endCdataSectionHandler) {
	p.endCdataSectionHandler = h
}

// SetDefaultHandler is XML_SetDefaultHandler: entity references are passed
// to the default handler instead of being expanded. expat has a single
// default-handler slot; the expand flag is what the two setters differ in.
func (p *Parser) SetDefaultHandler(h defaultHandler) {
	p.defaultHandler = h
	p.defaultExpandInternalEntities = false
}

// SetDefaultHandlerExpand is XML_SetDefaultHandlerExpand: entities are
// expanded and the default handler still sees everything else.
func (p *Parser) SetDefaultHandlerExpand(h defaultHandler) {
	p.defaultHandler = h
	p.defaultExpandInternalEntities = true
}

func (p *Parser) SetDoctypeDeclHandler(start startDoctypeDeclHandler, end endDoctypeDeclHandler) {
	p.startDoctypeDeclHandler = start
	p.endDoctypeDeclHandler = end
}
func (p *Parser) SetStartDoctypeDeclHandler(h startDoctypeDeclHandler) {
	p.startDoctypeDeclHandler = h
}
func (p *Parser) SetEndDoctypeDeclHandler(h endDoctypeDeclHandler) {
	p.endDoctypeDeclHandler = h
}
func (p *Parser) SetUnparsedEntityDeclHandler(h unparsedEntityDeclHandler) {
	p.unparsedEntityDeclHandler = h
}
func (p *Parser) SetNotationDeclHandler(h notationDeclHandler) { p.notationDeclHandler = h }
func (p *Parser) SetNamespaceDeclHandler(start startNamespaceDeclHandler, end endNamespaceDeclHandler) {
	p.startNamespaceDeclHandler = start
	p.endNamespaceDeclHandler = end
}
func (p *Parser) SetStartNamespaceDeclHandler(h startNamespaceDeclHandler) {
	p.startNamespaceDeclHandler = h
}
func (p *Parser) SetEndNamespaceDeclHandler(h endNamespaceDeclHandler) {
	p.endNamespaceDeclHandler = h
}
func (p *Parser) SetNotStandaloneHandler(h notStandaloneHandler) { p.notStandaloneHandler = h }
func (p *Parser) SetExternalEntityRefHandler(h externalEntityRefHandler) {
	p.externalEntityRefHandler = h
}
func (p *Parser) SetExternalEntityRefHandlerArg(arg *Parser) {
	if arg != nil {
		p.externalEntityRefHandlerArg = arg
	} else {
		p.externalEntityRefHandlerArg = p
	}
}
func (p *Parser) SetSkippedEntityHandler(h skippedEntityHandler) { p.skippedEntityHandler = h }
func (p *Parser) SetUnknownEncodingHandler(h unknownEncodingHandler, data any) {
	p.unknownEncodingHandler = h
	p.unknownEncodingHandlerData = data
}
func (p *Parser) SetElementDeclHandler(h elementDeclHandler) { p.elementDeclHandler = h }
func (p *Parser) SetAttlistDeclHandler(h attlistDeclHandler) { p.attlistDeclHandler = h }
func (p *Parser) SetEntityDeclHandler(h entityDeclHandler)   { p.entityDeclHandler = h }
func (p *Parser) SetXmlDeclHandler(h xmlDeclHandler)         { p.xmlDeclHandler = h }

func (p *Parser) SetReturnNSTriplet(do int) {
	if p.parsingStatus.parsing == XML_PARSING || p.parsingStatus.parsing == XML_SUSPENDED {
		return
	}
	// XML_SetReturnNSTriplet only takes effect when namespace processing
	// is active; expat silently ignores it otherwise.
	if !p.ns {
		return
	}
	p.nsTriplets = do != 0
}

func (p *Parser) SetParamEntityParsing(pep XMLParamEntityParsing) int {
	if p.parsingStatus.parsing == XML_PARSING || p.parsingStatus.parsing == XML_SUSPENDED {
		return 0
	}
	p.paramEntityParsing = pep
	return 1
}

func (p *Parser) SetHashSalt(salt [16]byte) int {
	if p.parentParser != nil {
		return p.root().setHashSalt(salt)
	}
	return p.setHashSalt(salt)
}

func (p *Parser) setHashSalt(salt [16]byte) int {
	if p.parsingStatus.parsing == XML_PARSING || p.parsingStatus.parsing == XML_SUSPENDED {
		return 0
	}
	p.hashSecretSalt = salt
	p.hashSecretSaltSet = true
	return 1
}

func (p *Parser) UseForeignDTD(useDTD bool) XMLError {
	if p.parsingStatus.parsing == XML_PARSING || p.parsingStatus.parsing == XML_SUSPENDED {
		return XML_ERROR_CANT_CHANGE_FEATURE_ONCE_PARSING
	}
	p.useForeignDTD = useDTD
	return XML_ERROR_NONE
}

func (p *Parser) SetBase(base xmlString) int {
	if base != nil {
		p.curBase = p.dtd.pool.copyString(base)
		if p.curBase == nil {
			return 0
		}
	} else {
		p.curBase = nil
	}
	return 1
}

func (p *Parser) GetBase() xmlString { return p.curBase }

func (p *Parser) SetEncoding(encodingName xmlString) XMLStatus {
	if p.parsingStatus.parsing == XML_PARSING || p.parsingStatus.parsing == XML_SUSPENDED {
		return XML_STATUS_ERROR
	}
	if encodingName == nil {
		p.protocolEncodingName = nil
	} else {
		p.protocolEncodingName = xdup(encodingName)
		if p.protocolEncodingName == nil {
			return XML_STATUS_ERROR
		}
	}
	return XML_STATUS_OK
}

// GetInputContext is XML_GetInputContext: it returns the current input buffer
// along with the byte offset of the current event and the buffer size.
// Offsets are meaningless unless XML_CONTEXT_BYTES retention applies; with the
// Go translation the whole unfed buffer tail is retained as in C.
func (p *Parser) GetInputContext() (buf []byte, offset, size int) {
	if p.eventPtr >= 0 && p.buffer != nil {
		return p.buffer, p.eventPtr, p.bufferEnd
	}
	return nil, 0, 0
}

func (p *Parser) GetSpecifiedAttributeCount() int { return p.nSpecifiedAtts }
func (p *Parser) GetIdAttributeIndex() int        { return p.idAttIndex }

// DefaultCurrent is XML_DefaultCurrent: it invokes the default handler for
// the inner text of the current open entity.
func (p *Parser) DefaultCurrent() {
	if p.defaultHandler != nil && p.openInternalEntities != nil {
		o := p.openInternalEntities
		p.defaultHandler(p.handlerArg, o.entity.textPtr[o.entity.processed:o.entity.textLen])
	}
}

// Aliases exported for the pyexpat module (internal/vm): XMLString is the
// package's xmlString, and the handler function types are the ones the
// XML_Set*Handler-style methods take.
type XMLString = xmlString
type StartElementHandler = startElementHandler
type EndElementHandler = endElementHandler
type CharacterDataHandler = characterDataHandler
type ProcessingInstructionHandler = processingInstructionHandler
type CommentHandler = commentHandler
type StartCdataSectionHandler = startCdataSectionHandler
type EndCdataSectionHandler = endCdataSectionHandler
type DefaultHandler = defaultHandler
type StartDoctypeDeclHandler = startDoctypeDeclHandler
type EndDoctypeDeclHandler = endDoctypeDeclHandler
type UnparsedEntityDeclHandler = unparsedEntityDeclHandler
type NotationDeclHandler = notationDeclHandler
type StartNamespaceDeclHandler = startNamespaceDeclHandler
type EndNamespaceDeclHandler = endNamespaceDeclHandler
type NotStandaloneHandler = notStandaloneHandler
type ExternalEntityRefHandler = externalEntityRefHandler
type SkippedEntityHandler = skippedEntityHandler
type UnknownEncodingHandler = unknownEncodingHandler
type ElementDeclHandler = elementDeclHandler
type AttlistDeclHandler = attlistDeclHandler
type EntityDeclHandler = entityDeclHandler
type XmlDeclHandler = xmlDeclHandler

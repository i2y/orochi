// Go translation of xmlparse.c's parser construction, buffering and public
// position/error operations. See COPYING.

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

import "fmt"

const (
	initBufferSize  = 1024
	initDataBufSize = 1024
	initAttsSize    = 16
	initTagBufSize  = 32
	expandSpare     = 24

	// The sizes of C's allocations on a 64-bit system, for the limit of
	// allocations: the header of expat_malloc and the structs.
	mallocHeader         = 16
	attributeAllocSize   = 32 // ATTRIBUTE
	tagAllocSize         = 96 // TAG
	bindingAllocSize     = 56 // BINDING
	nsAttAllocSize       = 24 // NS_ATT
	prefixAllocSize      = 16 // PREFIX
	attributeIDAllocSize = 24 // ATTRIBUTE_ID
	elementTypeAllocSize = 72 // ELEMENT_TYPE
	entityAllocSize      = 96 // ENTITY
	xmlContextBytes      = 1024

	expatBillionLaughsMaxAmplificationDefault float32 = 100.0
	expatBillionLaughsThresholdDefault        uint64  = 8388608
	expatAllocTrackerMaxAmplificationDefault  float32 = 100.0
	expatAllocTrackerThresholdDefault         uint64  = 67108864
)

var implicitContext = xstr("xml=http://www.w3.org/XML/1998/namespace")

func XMLErrorString(code XMLError) string {
	switch code {
	case XML_ERROR_NO_MEMORY:
		return "out of memory"
	case XML_ERROR_SYNTAX:
		return "syntax error"
	case XML_ERROR_NO_ELEMENTS:
		return "no element found"
	case XML_ERROR_INVALID_TOKEN:
		return "not well-formed (invalid token)"
	case XML_ERROR_UNCLOSED_TOKEN:
		return "unclosed token"
	case XML_ERROR_PARTIAL_CHAR:
		return "partial character"
	case XML_ERROR_TAG_MISMATCH:
		return "mismatched tag"
	case XML_ERROR_DUPLICATE_ATTRIBUTE:
		return "duplicate attribute"
	case XML_ERROR_JUNK_AFTER_DOC_ELEMENT:
		return "junk after document element"
	case XML_ERROR_PARAM_ENTITY_REF:
		return "illegal parameter entity reference"
	case XML_ERROR_UNDEFINED_ENTITY:
		return "undefined entity"
	case XML_ERROR_RECURSIVE_ENTITY_REF:
		return "recursive entity reference"
	case XML_ERROR_ASYNC_ENTITY:
		return "asynchronous entity"
	case XML_ERROR_BAD_CHAR_REF:
		return "reference to invalid character number"
	case XML_ERROR_BINARY_ENTITY_REF:
		return "reference to binary entity"
	case XML_ERROR_ATTRIBUTE_EXTERNAL_ENTITY_REF:
		return "reference to external entity in attribute"
	case XML_ERROR_MISPLACED_XML_PI:
		return "XML or text declaration not at start of entity"
	case XML_ERROR_UNKNOWN_ENCODING:
		return "unknown encoding"
	case XML_ERROR_INCORRECT_ENCODING:
		return "encoding specified in XML declaration is incorrect"
	case XML_ERROR_UNCLOSED_CDATA_SECTION:
		return "unclosed CDATA section"
	case XML_ERROR_EXTERNAL_ENTITY_HANDLING:
		return "error in processing external entity reference"
	case XML_ERROR_NOT_STANDALONE:
		return "document is not standalone"
	case XML_ERROR_UNEXPECTED_STATE:
		return "unexpected parser state - please send a bug report"
	case XML_ERROR_ENTITY_DECLARED_IN_PE:
		return "entity declared in parameter entity"
	case XML_ERROR_FEATURE_REQUIRES_XML_DTD:
		return "requested feature requires XML_DTD support in Expat"
	case XML_ERROR_CANT_CHANGE_FEATURE_ONCE_PARSING:
		return "cannot change setting once parsing has begun"
	case XML_ERROR_UNBOUND_PREFIX:
		return "unbound prefix"
	case XML_ERROR_UNDECLARING_PREFIX:
		return "must not undeclare prefix"
	case XML_ERROR_INCOMPLETE_PE:
		return "incomplete markup in parameter entity"
	case XML_ERROR_XML_DECL:
		return "XML declaration not well-formed"
	case XML_ERROR_TEXT_DECL:
		return "text declaration not well-formed"
	case XML_ERROR_PUBLICID:
		return "illegal character(s) in public id"
	case XML_ERROR_SUSPENDED:
		return "parser suspended"
	case XML_ERROR_NOT_SUSPENDED:
		return "parser not suspended"
	case XML_ERROR_ABORTED:
		return "parsing aborted"
	case XML_ERROR_FINISHED:
		return "parsing finished"
	case XML_ERROR_SUSPEND_PE:
		return "cannot suspend in external parameter entity"
	case XML_ERROR_RESERVED_PREFIX_XML:
		return "reserved prefix (xml) must not be undeclared or bound to another namespace name"
	case XML_ERROR_RESERVED_PREFIX_XMLNS:
		return "reserved prefix (xmlns) must not be declared or undeclared"
	case XML_ERROR_RESERVED_NAMESPACE_URI:
		return "prefix must not be bound to one of the reserved namespace names"
	case XML_ERROR_INVALID_ARGUMENT:
		return "invalid argument"
	case XML_ERROR_NO_BUFFER:
		return "a successful prior call to function XML_GetBuffer is required"
	case XML_ERROR_AMPLIFICATION_LIMIT_BREACH:
		return "limit on input amplification factor (from DTD and entities) breached"
	case XML_ERROR_NOT_STARTED:
		return "parser not started"
	}
	return ""
}

func XMLExpatVersion() string {
	return fmt.Sprintf("expat_%d.%d.%d", XML_MAJOR_VERSION, XML_MINOR_VERSION, XML_MICRO_VERSION)
}

func (p *Parser) root() *Parser {
	for p.parentParser != nil {
		p = p.parentParser
	}
	return p
}

func (p *Parser) allocIncreaseTolerable(increase uint64) bool {
	root := p.root()
	if increase == 0 {
		return true
	}
	if ^uint64(0)-root.allocTracker.bytesAllocated < increase {
		return false
	}
	newTotal := root.allocTracker.bytesAllocated + increase
	if newTotal >= root.allocTracker.activationThresholdBytes {
		// (float)newTotal / (float)countBytesDirect: +Inf for no direct bytes.
		amplification := float32(newTotal) / float32(root.accounting.countBytesDirect)
		if amplification > root.allocTracker.maximumAmplificationFactor {
			return false
		}
	}
	return true
}

func (p *Parser) trackAlloc(increase int) bool {
	if increase <= 0 {
		return true
	}
	root := p.root()
	if !p.allocIncreaseTolerable(uint64(increase)) {
		return false
	}
	p.ownBytesAllocated += uint64(increase)
	root.allocTracker.bytesAllocated += uint64(increase)
	if root.allocTracker.bytesAllocated > root.allocTracker.peakBytesAllocated {
		root.allocTracker.peakBytesAllocated = root.allocTracker.bytesAllocated
	}
	return true
}

// trackFree takes back trackAlloc(decrease) of the same parser.
func (p *Parser) trackFree(decrease int) {
	n := min(uint64(decrease), p.ownBytesAllocated)
	p.ownBytesAllocated -= n
	p.root().allocTracker.bytesAllocated -= n
}

// releaseAllocs stands for the frees of XML_ParserFree. orochi: Go's
// collector frees a parser some time after its last use, so
// callExternalEntityRefHandler calls this for the parsers of the entity when
// the handler returns, which is where they are freed in C.
func (p *Parser) releaseAllocs() {
	p.root().allocTracker.bytesAllocated -= p.ownBytesAllocated
	p.ownBytesAllocated = 0
}

func dtdCreate(p *Parser) *dtd {
	return &dtd{
		owner:           p,
		generalEntities: make(map[string]*entity),
		elementTypes:    make(map[string]*elementType),
		attributeIDs:    make(map[string]*attributeID),
		prefixes:        make(map[string]*prefixT),
		paramEntities:   make(map[string]*entity),
		keepProcessing:  true,
	}
}

func parserCreate(encodingName xmlString, namespaceSeparator byte, useNS bool, sharedDTD *dtd, parent *Parser) *Parser {
	p := &Parser{}
	p.parentParser = parent
	p.allocTracker.maximumAmplificationFactor = expatAllocTrackerMaxAmplificationDefault
	p.allocTracker.activationThresholdBytes = expatAllocTrackerThresholdDefault
	if parent != nil {
		// Only the root's counters are used.
		p.allocTracker = parent.root().allocTracker
	}
	if !p.trackAlloc(initAttsSize*attributeAllocSize + initDataBufSize + 2*mallocHeader) {
		return nil
	}
	p.attsSize = initAttsSize
	p.atts = make([]xmlAttribute, p.attsSize)
	p.appAtts = make([]xmlString, p.attsSize*2)
	p.appAttIDs = make([]*attributeID, len(p.appAtts))
	p.dataBuf = make([]byte, initDataBufSize)
	if sharedDTD != nil {
		p.dtd = sharedDTD
	} else {
		p.dtd = dtdCreate(p)
		p.dtd.pool.init(p)
		p.dtd.entityValuePool.init(p)
	}
	p.namespaceSeparator = '!'
	p.ns = useNS
	if useNS {
		p.namespaceSeparator = namespaceSeparator
		p.internalEncoding = xmlGetUtf8InternalEncoding(true)
	} else {
		p.internalEncoding = xmlGetUtf8InternalEncoding(false)
	}
	p.tempPool.init(p)
	p.temp2Pool.init(p)
	p.init(encodingName)
	return p
}

func ParserCreate(encodingName xmlString) *Parser {
	return parserCreate(encodingName, 0, false, nil, nil)
}

func ParserCreateNS(encodingName xmlString, namespaceSeparator byte) *Parser {
	return parserCreate(encodingName, namespaceSeparator, true, nil, nil)
}

func (p *Parser) init(encodingName xmlString) {
	p.processor = prologInitProcessor
	xmlPrologStateInit(&p.prologState)
	if encodingName != nil {
		p.protocolEncodingName = xdup(encodingName)
	}
	p.curBase = nil
	p.initEncoding = initEncoding{index: noEnc, encPtr: &p.encoding, ns: p.ns}
	if p.ns {
		p.encoding = initialScanEncodingNS
	} else {
		p.encoding = initialScanEncoding
	}
	p.userData = nil
	p.handlerArg = nil
	p.externalEntityRefHandlerArg = p
	p.bufferPtr = 0
	p.bufferEnd = 0
	p.parseEndByteIndex = 0
	p.parseEndPtr = 0
	p.partialTokenBytesBefore = 0
	p.reparseDeferralEnabled = true
	p.lastBufferRequestSize = 0
	p.declElementType = nil
	p.declAttributeID = nil
	p.declEntity = nil
	p.doctypeName = nil
	p.doctypeSysid = nil
	p.doctypePubid = nil
	p.declAttributeType = nil
	p.declNotationName = nil
	p.declNotationPublicID = nil
	p.declAttributeIsCdata = false
	p.declAttributeIsID = false
	p.position = position{}
	p.errorCode = XML_ERROR_NONE
	p.eventPtr = -1
	p.eventEndPtr = -1
	p.positionPtr = -1
	p.openInternalEntities = nil
	p.openAttributeEntities = nil
	p.openValueEntities = nil
	p.defaultExpandInternalEntities = true
	p.tagLevel = 0
	p.tagStack = nil
	p.inheritedBindings = nil
	p.nSpecifiedAtts = 0
	p.idAttIndex = -1
	p.unknownEncodingMem = nil
	p.unknownEncodingRelease = nil
	p.unknownEncodingData = nil
	p.parsingStatus.parsing = XML_INITIALIZED
	p.parsingStatus.finalBuffer = false
	p.reenter = false
	p.isParamEntity = false
	p.useForeignDTD = false
	p.paramEntityParsing = XML_PARAM_ENTITY_PARSING_NEVER
	p.hashSecretSalt = [16]byte{}
	p.hashSecretSaltSet = false
	p.accounting = accounting{
		maximumAmplificationFactor: expatBillionLaughsMaxAmplificationDefault,
		activationThresholdBytes:   expatBillionLaughsThresholdDefault,
		interruptAt:                interruptBytes,
	}
	p.accounting.setLookAt()
	p.entityStats = entityStats{}
}

func (p *Parser) startParsing() bool {
	// The hash salt affects only C hash-table layout, not Go maps.
	p.hashSecretSaltSet = true
	if p.ns {
		return p.setContext(implicitContext)
	}
	return true
}

func (p *Parser) callProcessor(data []byte, start, end int) (int, XMLError) {
	haveNow := end - start
	if p.reparseDeferralEnabled && !p.parsingStatus.finalBuffer {
		hadBefore := p.partialTokenBytesBefore
		availableBuffer := p.bufferPtr
		availableBuffer -= min(availableBuffer, xmlContextBytes)
		availableBuffer += p.bufferLim - p.bufferEnd
		enough := haveNow >= 2*hadBefore || p.lastBufferRequestSize > availableBuffer
		if !enough {
			return start, XML_ERROR_NONE
		}
	}
	endPtr := start
	var ret XMLError
	for {
		p.errorEndPtr = endPtr
		endPtr, ret = p.processor(p, data, endPtr, end)
		if ret != XML_ERROR_NONE {
			endPtr = p.errorEndPtr
		}
		if p.parsingStatus.parsing != XML_PARSING {
			p.reenter = false
		}
		if !p.reenter {
			break
		}
		p.reenter = false
		if ret != XML_ERROR_NONE {
			return endPtr, ret
		}
	}
	if ret == XML_ERROR_NONE {
		if endPtr == start {
			p.partialTokenBytesBefore = haveNow
		} else {
			p.partialTokenBytesBefore = 0
		}
	}
	return endPtr, ret
}

// setErrorEndPtr records that C has set the processor's *endPtr to pos, which
// is an offset in the text of enc.
//
// orochi: C's processors write the end of what they have consumed through a
// pointer, and mostly not when they fail: the parser then stays where it was
// before the call. A Go processor returns the end together with the error, so
// the few writes that C does before an error are recorded here, and
// callProcessor uses them. While an internal entity is processed, C's pointer
// is that of a local variable.
func (p *Parser) setErrorEndPtr(enc *encoding, pos int) {
	if enc == p.encoding {
		p.errorEndPtr = pos
	}
}

// GetBuffer is XML_GetBuffer. The returned slice must be filled before
// ParseBuffer(len, isFinal) is called.
func (p *Parser) GetBuffer(length int) []byte {
	if p.isCalledFromInsideHandler() {
		return nil
	}
	if length < 0 {
		p.errorCode = XML_ERROR_NO_MEMORY
		return nil
	}
	switch p.parsingStatus.parsing {
	case XML_SUSPENDED:
		p.errorCode = XML_ERROR_SUSPENDED
		return nil
	case XML_FINISHED:
		p.errorCode = XML_ERROR_FINISHED
		return nil
	}
	p.lastBufferRequestSize = length
	return p.internalGetBuffer(length)
}

// internalGetBuffer is internalGetBuffer64: GetBuffer without the status
// checks and without recording the request size.
func (p *Parser) internalGetBuffer(length int) []byte {
	if length > p.bufferLim-p.bufferEnd || p.buffer == nil {
		neededSize := length + (p.bufferEnd - p.bufferPtr)
		keep := p.bufferPtr
		if keep > xmlContextBytes {
			keep = xmlContextBytes
		}
		neededSize += keep
		if p.buffer != nil && neededSize <= p.bufferLim {
			offset := p.bufferPtr - keep
			if offset > 0 {
				copy(p.buffer, p.buffer[offset:p.bufferEnd])
				p.bufferEnd -= offset
				p.bufferPtr -= offset
			}
		} else {
			bufferSize := p.bufferLim
			if bufferSize == 0 {
				bufferSize = initBufferSize
			}
			for bufferSize < neededSize {
				bufferSize *= 2
			}
			newBuf := make([]byte, bufferSize)
			if p.buffer != nil {
				copy(newBuf, p.buffer[p.bufferPtr-keep:p.bufferEnd])
			}
			p.bufferEnd = (p.bufferEnd - p.bufferPtr) + keep
			p.bufferPtr = keep
			p.buffer = newBuf
			p.bufferLim = bufferSize
		}
		p.eventPtr = -1
		p.eventEndPtr = -1
		p.positionPtr = -1
	}
	return p.buffer[p.bufferEnd : p.bufferEnd+length]
}

func (p *Parser) Parse(s []byte, isFinal bool) XMLStatus {
	if p.isCalledFromInsideHandler() {
		return XML_STATUS_ERROR
	}
	if s == nil && len(s) != 0 {
		p.errorCode = XML_ERROR_INVALID_ARGUMENT
		return XML_STATUS_ERROR
	}
	switch p.parsingStatus.parsing {
	case XML_SUSPENDED:
		p.errorCode = XML_ERROR_SUSPENDED
		return XML_STATUS_ERROR
	case XML_FINISHED:
		p.errorCode = XML_ERROR_FINISHED
		return XML_STATUS_ERROR
	case XML_INITIALIZED:
		if p.parentParser == nil && !p.startParsing() {
			p.errorCode = XML_ERROR_NO_MEMORY
			return XML_STATUS_ERROR
		}
		fallthrough
	default:
		p.parsingStatus.parsing = XML_PARSING
	}
	if p.parseEndByteIndex == 0 {
		return p.parseFirst(s, isFinal)
	}
	buf := p.GetBuffer(len(s))
	if buf == nil && len(s) != 0 {
		return XML_STATUS_ERROR
	}
	copy(buf, s)
	return p.ParseBuffer(len(s), isFinal)
}

// parseFirst is the branch of XML_Parse64 that parses the first chunk of a
// document in place, without copying it into the parser's buffer: only the
// unparsed rest and the context bytes are copied afterwards. Positions are
// offsets in s while it runs, as the parser's buffer is then s itself.
func (p *Parser) parseFirst(s []byte, isFinal bool) XMLStatus {
	if s == nil {
		s = []byte{}
	}
	n := len(s)
	// orochi: a position of an earlier call is not one in s. C compares the
	// pointers with s, and finds that they are not.
	p.eventPtr, p.eventEndPtr = -1, -1
	p.lastBufferRequestSize = n
	p.parseEndByteIndex += int64(n)
	p.positionPtr = 0
	p.parsingStatus.finalBuffer = isFinal

	bufferBackup, bufferPtrBackup, bufferEndBackup, bufferLimBackup := p.buffer, p.bufferPtr, p.bufferEnd, p.bufferLim
	p.buffer, p.bufferPtr, p.bufferEnd, p.bufferLim = s, 0, n, n
	p.parseEndPtr = n
	end, errCode := p.callProcessor(s, 0, n)
	p.errorCode = errCode
	p.buffer, p.bufferPtr, p.bufferEnd, p.bufferLim = bufferBackup, bufferPtrBackup, bufferEndBackup, bufferLimBackup

	if p.errorCode != XML_ERROR_NONE {
		// eventPtr cannot keep pointing into s, which the caller may reuse.
		if p.eventPtr >= 0 && p.eventPtr <= n {
			rewindBy := n - p.eventPtr
			if p.encoding != nil && p.positionPtr >= 0 {
				updatePosition(p.encoding, s, p.positionPtr, p.eventPtr, &p.position)
			}
			p.positionPtr = p.eventPtr
			if p.buffer == nil {
				code := p.errorCode
				if p.internalGetBuffer(1) == nil {
					p.errorCode = code
					p.eventPtr, p.eventEndPtr = -1, -1
					p.processor = errorProcessor
					return XML_STATUS_ERROR
				}
			}
			p.eventPtr, p.eventEndPtr = p.bufferPtr, p.bufferPtr
			p.positionPtr = p.eventPtr
			p.parseEndPtr = p.eventPtr
			p.parseEndByteIndex -= int64(rewindBy)
		} else {
			p.eventPtr, p.eventEndPtr = -1, -1
			p.positionPtr = -1
		}
		p.processor = errorProcessor
		return XML_STATUS_ERROR
	}

	eventContextSize, eventLen := 0, 0
	if p.isInsideEntity() && p.eventPtr >= 0 && p.eventPtr <= end {
		eventContextSize = end - p.eventPtr
		if p.eventEndPtr >= 0 {
			eventLen = p.eventEndPtr - p.eventPtr
		}
	}

	result := XML_STATUS_OK
	switch p.parsingStatus.parsing {
	case XML_SUSPENDED:
		result = XML_STATUS_SUSPENDED
	case XML_INITIALIZED, XML_PARSING:
		if isFinal {
			p.parsingStatus.parsing = XML_FINISHED
		}
	}

	if p.encoding != nil {
		updatePosition(p.encoding, s, p.positionPtr, end, &p.position)
	}
	p.positionPtr = end

	nLeftOver := n - end
	contextSize := max(xmlContextBytes, eventContextSize)
	bytesToCopy := contextSize + nLeftOver
	if contextSize > n-nLeftOver {
		bytesToCopy = n
	}
	if bytesToCopy > 0 {
		if p.internalGetBuffer(bytesToCopy) == nil {
			p.eventPtr, p.eventEndPtr = -1, -1
			p.processor = errorProcessor
			return XML_STATUS_ERROR
		}
		copy(p.buffer, s[n-bytesToCopy:])
	} else if p.buffer == nil {
		if p.internalGetBuffer(1) == nil {
			p.eventPtr, p.eventEndPtr = -1, -1
			p.processor = errorProcessor
			return XML_STATUS_ERROR
		}
	}
	p.bufferPtr = bytesToCopy - nLeftOver
	p.bufferEnd = bytesToCopy
	p.positionPtr = p.bufferPtr
	p.parseEndPtr = p.bufferEnd
	p.eventPtr = p.bufferPtr - eventContextSize
	p.eventEndPtr = p.eventPtr + eventLen
	return result
}

func (p *Parser) ParseBuffer(length int, isFinal bool) XMLStatus {
	result := XML_STATUS_OK
	if p.isCalledFromInsideHandler() {
		return XML_STATUS_ERROR
	}
	if length < 0 {
		p.errorCode = XML_ERROR_INVALID_ARGUMENT
		return XML_STATUS_ERROR
	}
	switch p.parsingStatus.parsing {
	case XML_SUSPENDED:
		p.errorCode = XML_ERROR_SUSPENDED
		return XML_STATUS_ERROR
	case XML_FINISHED:
		p.errorCode = XML_ERROR_FINISHED
		return XML_STATUS_ERROR
	case XML_INITIALIZED:
		if p.buffer == nil {
			p.errorCode = XML_ERROR_NO_BUFFER
			return XML_STATUS_ERROR
		}
		if p.parentParser == nil && !p.startParsing() {
			p.errorCode = XML_ERROR_NO_MEMORY
			return XML_STATUS_ERROR
		}
		fallthrough
	default:
		p.parsingStatus.parsing = XML_PARSING
	}

	if length > p.bufferLim-p.bufferEnd {
		p.errorCode = XML_ERROR_INVALID_ARGUMENT
		return XML_STATUS_ERROR
	}

	start := p.bufferPtr
	p.positionPtr = start
	p.bufferEnd += length
	p.parseEndPtr = p.bufferEnd
	p.parseEndByteIndex += int64(length)
	p.parsingStatus.finalBuffer = isFinal

	var endPtr int
	endPtr, p.errorCode = p.callProcessor(p.buffer, start, p.parseEndPtr)
	p.bufferPtr = endPtr
	if p.errorCode != XML_ERROR_NONE {
		p.eventEndPtr = p.eventPtr
		p.processor = errorProcessor
		return XML_STATUS_ERROR
	}
	switch p.parsingStatus.parsing {
	case XML_SUSPENDED:
		result = XML_STATUS_SUSPENDED
	case XML_INITIALIZED, XML_PARSING:
		if isFinal {
			p.parsingStatus.parsing = XML_FINISHED
			return result
		}
	}
	if p.encoding != nil && p.positionPtr >= 0 {
		updatePosition(p.encoding, p.buffer, p.positionPtr, p.bufferPtr, &p.position)
	}
	p.positionPtr = p.bufferPtr
	p.advanceEventPtr()
	return result
}

// isInsideEntity is isInsideEntity: an internal entity, an attribute value
// entity or an entity value is open.
func (p *Parser) isInsideEntity() bool {
	return p.openInternalEntities != nil || p.openAttributeEntities != nil || p.openValueEntities != nil
}

// advanceEventPtr is advanceEventPtr: it advances or sets eventPtr if (a) it
// is NULL or (b) it points into the parse buffer but behind bufferPtr.
func (p *Parser) advanceEventPtr() {
	if p.buffer == nil {
		return
	}
	if p.isInsideEntity() {
		return
	}
	if p.eventPtr < 0 || (p.eventPtr >= 0 && p.eventPtr < p.bufferPtr) {
		p.eventPtr = p.bufferPtr
		if p.eventEndPtr >= 0 && p.eventEndPtr < p.eventPtr {
			p.eventEndPtr = p.bufferPtr
		}
	}
}

func (p *Parser) StopParser(resumable bool) XMLStatus {
	switch p.parsingStatus.parsing {
	case XML_INITIALIZED:
		p.errorCode = XML_ERROR_NOT_STARTED
		return XML_STATUS_ERROR
	case XML_SUSPENDED:
		if resumable {
			p.errorCode = XML_ERROR_SUSPENDED
			return XML_STATUS_ERROR
		}
		p.parsingStatus.parsing = XML_FINISHED
	case XML_FINISHED:
		p.errorCode = XML_ERROR_FINISHED
		return XML_STATUS_ERROR
	case XML_PARSING:
		if resumable {
			if p.isParamEntity {
				p.errorCode = XML_ERROR_SUSPEND_PE
				return XML_STATUS_ERROR
			}
			p.parsingStatus.parsing = XML_SUSPENDED
		} else {
			p.parsingStatus.parsing = XML_FINISHED
		}
	}
	return XML_STATUS_OK
}

func (p *Parser) ResumeParser() XMLStatus {
	result := XML_STATUS_OK
	if p.isCalledFromInsideHandler() {
		return XML_STATUS_ERROR
	}
	if p.parsingStatus.parsing != XML_SUSPENDED {
		p.errorCode = XML_ERROR_NOT_SUSPENDED
		return XML_STATUS_ERROR
	}
	p.parsingStatus.parsing = XML_PARSING
	p.bufferPtr, p.errorCode = p.callProcessor(p.buffer, p.bufferPtr, p.parseEndPtr)
	if p.errorCode != XML_ERROR_NONE {
		p.eventEndPtr = p.eventPtr
		p.processor = errorProcessor
		return XML_STATUS_ERROR
	}
	switch p.parsingStatus.parsing {
	case XML_SUSPENDED:
		result = XML_STATUS_SUSPENDED
	case XML_INITIALIZED, XML_PARSING:
		if p.parsingStatus.finalBuffer {
			p.parsingStatus.parsing = XML_FINISHED
			return result
		}
	}
	if p.encoding != nil && p.positionPtr >= 0 {
		updatePosition(p.encoding, p.buffer, p.positionPtr, p.bufferPtr, &p.position)
	}
	p.positionPtr = p.bufferPtr
	p.advanceEventPtr()
	return result
}

func (p *Parser) GetErrorCode() XMLError { return p.errorCode }

func (p *Parser) GetCurrentByteIndex() int64 {
	if p.eventPtr < 0 {
		return -1
	}
	return p.parseEndByteIndex - int64(p.parseEndPtr-p.eventPtr)
}

func (p *Parser) GetCurrentByteCount() int {
	if p.eventEndPtr < 0 || p.eventPtr < 0 {
		return 0
	}
	return p.eventEndPtr - p.eventPtr
}

func (p *Parser) updateEventPosition() {
	if p.eventPtr >= 0 && p.positionPtr >= 0 && p.eventPtr >= p.positionPtr && p.encoding != nil {
		updatePosition(p.encoding, p.buffer, p.positionPtr, p.eventPtr, &p.position)
		p.positionPtr = p.eventPtr
	}
}

func (p *Parser) GetCurrentLineNumber() uint64 {
	p.updateEventPosition()
	return p.position.lineNumber + 1
}

func (p *Parser) GetCurrentColumnNumber() uint64 {
	p.updateEventPosition()
	return p.position.columnNumber
}

func (p *Parser) setBillionLaughsAttackProtectionMaximumAmplification(v float32) XMLPropError {
	if p == nil {
		return XML_PROP_ERROR_PARSER_NULL
	}
	if p.parentParser != nil {
		return XML_PROP_ERROR_PARSER_NOT_ROOT
	}
	if v != v || v < 1.0 {
		return XML_PROP_ERROR_INVALID_VALUE
	}
	p.accounting.maximumAmplificationFactor = v
	return XML_PROP_ERROR_NONE
}

func (p *Parser) setBillionLaughsAttackProtectionActivationThreshold(v uint64) XMLPropError {
	if p == nil {
		return XML_PROP_ERROR_PARSER_NULL
	}
	if p.parentParser != nil {
		return XML_PROP_ERROR_PARSER_NOT_ROOT
	}
	p.accounting.activationThresholdBytes = v
	p.accounting.setLookAt()
	return XML_PROP_ERROR_NONE
}

func (p *Parser) setAllocTrackerMaximumAmplification(v float32) XMLPropError {
	if p == nil {
		return XML_PROP_ERROR_PARSER_NULL
	}
	if p.parentParser != nil {
		return XML_PROP_ERROR_PARSER_NOT_ROOT
	}
	if v != v || v < 1.0 {
		return XML_PROP_ERROR_INVALID_VALUE
	}
	p.allocTracker.maximumAmplificationFactor = v
	return XML_PROP_ERROR_NONE
}

func (p *Parser) setAllocTrackerActivationThreshold(v uint64) XMLPropError {
	if p == nil {
		return XML_PROP_ERROR_PARSER_NULL
	}
	if p.parentParser != nil {
		return XML_PROP_ERROR_PARSER_NOT_ROOT
	}
	p.allocTracker.activationThresholdBytes = v
	return XML_PROP_ERROR_NONE
}

func (p *Parser) setReparseDeferralEnabled(enabled bool) XMLPropError {
	if p == nil {
		return XML_PROP_ERROR_PARSER_NULL
	}
	// C's XML_SetReparseDeferralEnabled accepts the change at any time,
	// mid-parse included; only the argument validation can fail (a value
	// other than XML_TRUE or XML_FALSE, which a Go bool cannot hold).
	p.reparseDeferralEnabled = enabled
	return XML_PROP_ERROR_NONE
}

func (p *Parser) SetBillionLaughsAttackProtectionMaximumAmplification(v float32) bool {
	return p.setBillionLaughsAttackProtectionMaximumAmplification(v) == XML_PROP_ERROR_NONE
}

func (p *Parser) SetBillionLaughsAttackProtectionActivationThreshold(v uint64) bool {
	return p.setBillionLaughsAttackProtectionActivationThreshold(v) == XML_PROP_ERROR_NONE
}

func (p *Parser) SetAllocTrackerMaximumAmplification(v float32) bool {
	return p.setAllocTrackerMaximumAmplification(v) == XML_PROP_ERROR_NONE
}

func (p *Parser) SetAllocTrackerActivationThreshold(v uint64) bool {
	return p.setAllocTrackerActivationThreshold(v) == XML_PROP_ERROR_NONE
}

func (p *Parser) SetReparseDeferralEnabled(enabled bool) bool {
	return p.setReparseDeferralEnabled(enabled) == XML_PROP_ERROR_NONE
}

// SetPropertyBool is XML_SetPropertyBool.
func (p *Parser) SetPropertyBool(property XMLParserProperty, value bool) XMLPropError {
	if p == nil {
		return XML_PROP_ERROR_PARSER_NULL
	}
	switch property {
	case XML_PROP_ALLOC_TRACKER_ACTIVATION_THRESHOLD,
		XML_PROP_ALLOC_TRACKER_MAXIMUM_AMPLIFICATION,
		XML_PROP_BILLION_LAUGHS_ACTIVATION_THRESHOLD,
		XML_PROP_BILLION_LAUGHS_MAXIMUM_AMPLIFICATION:
		return XML_PROP_ERROR_INVALID_TYPE
	case XML_PROP_REPARSE_DEFERRAL_ENABLED:
		return p.setReparseDeferralEnabled(value)
	}
	return XML_PROP_ERROR_INVALID_KEY
}

// SetPropertyDouble is XML_SetPropertyDouble.
func (p *Parser) SetPropertyDouble(property XMLParserProperty, value float64) XMLPropError {
	if p == nil {
		return XML_PROP_ERROR_PARSER_NULL
	}
	switch property {
	case XML_PROP_ALLOC_TRACKER_MAXIMUM_AMPLIFICATION:
		return p.setAllocTrackerMaximumAmplification(float32(value))
	case XML_PROP_BILLION_LAUGHS_MAXIMUM_AMPLIFICATION:
		return p.setBillionLaughsAttackProtectionMaximumAmplification(float32(value))
	case XML_PROP_ALLOC_TRACKER_ACTIVATION_THRESHOLD,
		XML_PROP_BILLION_LAUGHS_ACTIVATION_THRESHOLD,
		XML_PROP_REPARSE_DEFERRAL_ENABLED:
		return XML_PROP_ERROR_INVALID_TYPE
	}
	return XML_PROP_ERROR_INVALID_KEY
}

// SetPropertyUInt64 is XML_SetPropertyUInt64.
func (p *Parser) SetPropertyUInt64(property XMLParserProperty, value uint64) XMLPropError {
	if p == nil {
		return XML_PROP_ERROR_PARSER_NULL
	}
	switch property {
	case XML_PROP_ALLOC_TRACKER_ACTIVATION_THRESHOLD:
		return p.setAllocTrackerActivationThreshold(value)
	case XML_PROP_BILLION_LAUGHS_ACTIVATION_THRESHOLD:
		return p.setBillionLaughsAttackProtectionActivationThreshold(value)
	case XML_PROP_ALLOC_TRACKER_MAXIMUM_AMPLIFICATION,
		XML_PROP_BILLION_LAUGHS_MAXIMUM_AMPLIFICATION,
		XML_PROP_REPARSE_DEFERRAL_ENABLED:
		return XML_PROP_ERROR_INVALID_TYPE
	}
	return XML_PROP_ERROR_INVALID_KEY
}

// GetPropertyBool is XML_GetPropertyBool. orochi: the C out-pointer value
// (whose NULL gives XML_PROP_ERROR_INVALID_VALUE) is the first result.
func (p *Parser) GetPropertyBool(property XMLParserProperty) (bool, XMLPropError) {
	if p == nil {
		return false, XML_PROP_ERROR_PARSER_NULL
	}
	switch property {
	case XML_PROP_ALLOC_TRACKER_ACTIVATION_THRESHOLD,
		XML_PROP_ALLOC_TRACKER_MAXIMUM_AMPLIFICATION,
		XML_PROP_BILLION_LAUGHS_ACTIVATION_THRESHOLD,
		XML_PROP_BILLION_LAUGHS_MAXIMUM_AMPLIFICATION:
		return false, XML_PROP_ERROR_INVALID_TYPE
	case XML_PROP_REPARSE_DEFERRAL_ENABLED:
		return p.reparseDeferralEnabled, XML_PROP_ERROR_NONE
	}
	return false, XML_PROP_ERROR_INVALID_KEY
}

// GetPropertyDouble is XML_GetPropertyDouble.
func (p *Parser) GetPropertyDouble(property XMLParserProperty) (float64, XMLPropError) {
	if p == nil {
		return 0, XML_PROP_ERROR_PARSER_NULL
	}
	switch property {
	case XML_PROP_BILLION_LAUGHS_MAXIMUM_AMPLIFICATION:
		return float64(p.accounting.maximumAmplificationFactor), XML_PROP_ERROR_NONE
	case XML_PROP_ALLOC_TRACKER_MAXIMUM_AMPLIFICATION:
		return float64(p.allocTracker.maximumAmplificationFactor), XML_PROP_ERROR_NONE
	case XML_PROP_ALLOC_TRACKER_ACTIVATION_THRESHOLD,
		XML_PROP_BILLION_LAUGHS_ACTIVATION_THRESHOLD,
		XML_PROP_REPARSE_DEFERRAL_ENABLED:
		return 0, XML_PROP_ERROR_INVALID_TYPE
	}
	return 0, XML_PROP_ERROR_INVALID_KEY
}

// GetPropertyUInt64 is XML_GetPropertyUInt64.
func (p *Parser) GetPropertyUInt64(property XMLParserProperty) (uint64, XMLPropError) {
	if p == nil {
		return 0, XML_PROP_ERROR_PARSER_NULL
	}
	switch property {
	case XML_PROP_BILLION_LAUGHS_ACTIVATION_THRESHOLD:
		return p.accounting.activationThresholdBytes, XML_PROP_ERROR_NONE
	case XML_PROP_ALLOC_TRACKER_ACTIVATION_THRESHOLD:
		return p.allocTracker.activationThresholdBytes, XML_PROP_ERROR_NONE
	case XML_PROP_ALLOC_TRACKER_MAXIMUM_AMPLIFICATION,
		XML_PROP_BILLION_LAUGHS_MAXIMUM_AMPLIFICATION,
		XML_PROP_REPARSE_DEFERRAL_ENABLED:
		return 0, XML_PROP_ERROR_INVALID_TYPE
	}
	return 0, XML_PROP_ERROR_INVALID_KEY
}

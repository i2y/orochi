// Go translation of CPython 3.15.3 Modules/expat/xmlparse.c (data types).
// Memory ownership and reference counting are Go's; strings are UTF-8 byte
// slices without C's terminating NUL. A nil xmlString is C's NULL. See COPYING.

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

type xmlString []byte

func xdup(s xmlString) xmlString {
	if s == nil {
		return nil
	}
	out := make(xmlString, len(s))
	copy(out, s)
	return out
}

func xkey(s xmlString) string { return string(s) }

func xstr(s string) xmlString {
	out := make(xmlString, len(s))
	copy(out, s)
	return out
}

type binding struct {
	prefix            *prefixT
	nextTagBinding    *binding
	prevPrefixBinding *binding
	attID             *attributeID
	uri               []byte // of length uriLen, in a buffer of uriAlloc bytes
	uriLen            int
	uriAlloc          int
}

type prefixT struct {
	name    xmlString
	binding *binding
}

type tagName struct {
	str       xmlString
	localPart xmlString
	prefix    xmlString
	strLen    int
	uriLen    int
	prefixLen int
}

type tag struct {
	parent        *tag
	rawName       []byte
	rawNameLength int
	bufSize       int // the size of C's buffer of the names
	name          tagName
	bindings      *binding
}

type entity struct {
	name       xmlString
	textPtr    []byte
	textLen    int
	processed  int
	systemID   xmlString
	base       xmlString
	publicID   xmlString
	notation   xmlString
	open       bool
	hasMore    bool
	isParam    bool
	isInternal bool

	// expandedSize is the indirect accounting bytes charged when this entity
	// is expanded: 1 per text character, plus each reference's "&name;" or
	// "%name;" token length and its own expansion. Matches
	// XML_ACCOUNT_ENTITY_EXPANSION, so it is not the replacement-text size.
	// 0 means "not computed yet" (an empty entity is 0 too, told apart by
	// textLen == 0).
	expandedSize uint64
	// beingAnalyzed is set while the entity is on the
	// resolveEntityClosureExpandedSize depth-first search stack, for cycle
	// detection.
	beingAnalyzed bool
	// scanPtr is the cursor into textPtr (0..textLen) of the size scan.
	scanPtr int
}

type contentScaffold struct {
	typ        XMLContentType
	quant      XMLContentQuant
	name       xmlString
	firstchild int
	lastchild  int
	childcnt   int
	nextsib    int
}

type attributeID struct {
	name           xmlString
	prefix         *prefixT
	maybeTokenized bool
	xmlns          bool
	specified      int // orochi: C stores this flag in the byte before name.
}

type defaultAttribute struct {
	id      *attributeID
	isCdata bool
	value   xmlString
}

type nsAtt struct {
	version uint64
	hash    uint64
	uriName xmlString
}

type elementType struct {
	name           xmlString
	prefix         *prefixT
	idAtt          *attributeID
	nDefaultAtts   int
	defaultAtts    []defaultAttribute
	defaultAttsMap map[string]int // attribute name -> index of its first declaration in defaultAtts (NAME_AND_DEFAULT_ATTRIBUTE)
}

type dtd struct {
	pool            stringPool
	entityValuePool stringPool
	owner           *Parser // the parser that made the dtd, whose allocations its are
	generalEntities map[string]*entity
	elementTypes    map[string]*elementType
	attributeIDs    map[string]*attributeID
	prefixes        map[string]*prefixT
	paramEntities   map[string]*entity

	keepProcessing     bool
	hasParamEntityRefs bool
	standalone         bool
	paramEntityRead    bool
	defaultPrefix      prefixT

	in_eldecl        bool
	scaffold         []contentScaffold
	contentStringLen uint
	scaffSize        uint
	scaffCount       uint
	scaffLevel       int
	scaffIndex       []int
}

type entityType int

const (
	entityInternal entityType = iota
	entityAttribute
	entityValue
)

type openInternalEntity struct {
	internalEventPtr    int
	internalEventEndPtr int
	hasInternalEvent    bool
	next                *openInternalEntity
	entity              *entity
	startTagLevel       int
	betweenDecl         bool
	typ                 entityType
}

type xmlAccount int

const (
	XML_ACCOUNT_DIRECT xmlAccount = iota
	XML_ACCOUNT_ENTITY_EXPANSION
	XML_ACCOUNT_NONE
)

type accounting struct {
	countBytesDirect           uint64
	countBytesIndirect         uint64
	maximumAmplificationFactor float32
	activationThresholdBytes   uint64

	// orochi: the interrupt of a long parse (SetInterruptHandler) is asked for
	// at the byte count interruptAt, and after interruptWork units of the work
	// that the byte counts do not show. lookAt is the byte count from which on
	// accountingDiffTolerated has more to do than to count.
	lookAt      uint64
	interruptAt uint64
	work        int
}

// setLookAt sets lookAt after a change of what it depends on.
func (a *accounting) setLookAt() { a.lookAt = min(a.activationThresholdBytes, a.interruptAt) }

type mallocTracker struct {
	bytesAllocated             uint64
	peakBytesAllocated         uint64
	maximumAmplificationFactor float32
	activationThresholdBytes   uint64
}

type entityStats struct {
	countEverOpened  uint
	currentDepth     uint
	maximumDepthSeen uint
}

type parsingStatus struct {
	parsing     XMLParsingStatus
	finalBuffer bool
}

// Handler fields use UTF-8 bytes. Optional strings are nil for C NULL.
type startElementHandler func(userData any, name xmlString, atts []xmlString)
type endElementHandler func(userData any, name xmlString)
type characterDataHandler func(userData any, data []byte)
type processingInstructionHandler func(userData any, target, data xmlString)
type commentHandler func(userData any, data xmlString)
type startCdataSectionHandler func(userData any)
type endCdataSectionHandler func(userData any)
type defaultHandler func(userData any, data []byte)
type startDoctypeDeclHandler func(userData any, doctypeName, sysid, pubid xmlString, hasInternalSubset int)
type endDoctypeDeclHandler func(userData any)
type unparsedEntityDeclHandler func(userData any, entityName, base, systemID, publicID, notationName xmlString)
type notationDeclHandler func(userData any, notationName, base, systemID, publicID xmlString)
type startNamespaceDeclHandler func(userData any, prefix, uri xmlString)
type endNamespaceDeclHandler func(userData any, prefix xmlString)
type notStandaloneHandler func(userData any) int
type externalEntityRefHandler func(parser *Parser, context, base, systemID, publicID xmlString) int
type skippedEntityHandler func(userData any, entityName xmlString, isParameterEntity int)
type elementDeclHandler func(userData any, name xmlString, model *XMLContent)
type attlistDeclHandler func(userData any, elname, attname, attType, dflt xmlString, isrequired int)
type entityDeclHandler func(userData any, entityName xmlString, isParameterEntity int, value []byte, base, systemID, publicID, notationName xmlString)
type xmlDeclHandler func(userData any, version, encoding xmlString, standalone int)
type unknownEncodingHandler func(userData any, name xmlString, info *XMLEncoding) int

// XMLEncoding is expat's XML_Encoding for unknown single-byte encodings.
type XMLEncoding struct {
	Map     [256]int
	Data    any
	Convert unknownConverter
	Release func(any)
}

type processor func(parser *Parser, data []byte, start, end int) (int, XMLError)

// Parser is xmlparse.c's XML_ParserStruct. Buffer positions are byte offsets
// in buffer, not pointers; internal entity event positions are offsets in the
// entity's text.
type Parser struct {
	userData   any
	handlerArg any

	buffer    []byte
	bufferPtr int
	bufferEnd int
	bufferLim int

	parseEndByteIndex       int64
	parseEndPtr             int
	partialTokenBytesBefore int
	errorEndPtr             int // orochi: see setErrorEndPtr.
	reparseDeferralEnabled  bool
	lastBufferRequestSize   int
	dataBuf                 []byte

	startElementHandler          startElementHandler
	endElementHandler            endElementHandler
	characterDataHandler         characterDataHandler
	processingInstructionHandler processingInstructionHandler
	commentHandler               commentHandler
	startCdataSectionHandler     startCdataSectionHandler
	endCdataSectionHandler       endCdataSectionHandler
	defaultHandler               defaultHandler
	startDoctypeDeclHandler      startDoctypeDeclHandler
	endDoctypeDeclHandler        endDoctypeDeclHandler
	unparsedEntityDeclHandler    unparsedEntityDeclHandler
	notationDeclHandler          notationDeclHandler
	startNamespaceDeclHandler    startNamespaceDeclHandler
	endNamespaceDeclHandler      endNamespaceDeclHandler
	notStandaloneHandler         notStandaloneHandler
	externalEntityRefHandler     externalEntityRefHandler
	externalEntityRefHandlerArg  *Parser
	skippedEntityHandler         skippedEntityHandler
	unknownEncodingHandler       unknownEncodingHandler
	unknownEncodingHandlerData   any
	elementDeclHandler           elementDeclHandler
	attlistDeclHandler           attlistDeclHandler
	entityDeclHandler            entityDeclHandler
	xmlDeclHandler               xmlDeclHandler
	interruptHandler             func() bool // orochi: see SetInterruptHandler

	encoding               *encoding
	initEncoding           initEncoding
	internalEncoding       *encoding
	protocolEncodingName   xmlString
	ns                     bool
	nsTriplets             bool
	unknownEncodingMem     *encoding
	unknownEncodingData    any
	unknownEncodingRelease func(any)

	prologState prologState
	processor   processor
	errorCode   XMLError
	eventPtr    int
	eventEndPtr int
	positionPtr int
	position    position

	openInternalEntities  *openInternalEntity
	freeInternalEntities  *openInternalEntity
	openAttributeEntities *openInternalEntity
	freeAttributeEntities *openInternalEntity
	openValueEntities     *openInternalEntity
	freeValueEntities     *openInternalEntity

	defaultExpandInternalEntities bool
	tagLevel                      int
	declEntity                    *entity
	doctypeName                   xmlString
	doctypeSysid                  xmlString
	doctypePubid                  xmlString
	declAttributeType             xmlString
	declAttributeTypeAcc          []byte
	declNotationName              xmlString
	declNotationPublicID          xmlString
	declElementType               *elementType
	declAttributeID               *attributeID
	declAttributeIsCdata          bool
	declAttributeIsID             bool
	dtd                           *dtd
	curBase                       xmlString
	tagStack                      *tag
	freeTagList                   *tag
	inheritedBindings             *binding
	freeBindingList               *binding
	attsSize                      int
	nSpecifiedAtts                int
	idAttIndex                    int
	handlerCallDepth              int
	atts                          []xmlAttribute
	appAtts                       []xmlString
	appAttIDs                     []*attributeID // of the names in appAtts
	nsAtts                        []nsAtt
	nsAttsVersion                 uint64
	nsAttsPower                   uint8
	tempPool                      stringPool
	temp2Pool                     stringPool
	groupConnector                []byte
	groupSize                     uint
	namespaceSeparator            byte
	parentParser                  *Parser
	parsingStatus                 parsingStatus
	isParamEntity                 bool
	useForeignDTD                 bool
	paramEntityParsing            XMLParamEntityParsing
	hashSecretSalt                [16]byte
	hashSecretSaltSet             bool
	accounting                    accounting
	allocTracker                  mallocTracker
	ownBytesAllocated             uint64    // what trackAlloc of this parser added to the root's count
	entityParsers                 []*Parser // the parsers that the running external entity reference handler made
	inEntityRefHandler            int
	entityStats                   entityStats
	reenter                       bool
}

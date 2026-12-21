// Go translation of CPython 3.15.3 Modules/expat/expat.h, xmltok.h and
// xmltok_impl.h (the public constants and small data types of expat 2.11.0).
// See COPYING.

// The notice of Modules/expat/expat.h:
//                             __  __            _
//                          ___\ \/ /_ __   __ _| |_
//                         / _ \\  /| '_ \ / _` | __|
//                        |  __//  \| |_) | (_| | |_
//                         \___/_/\_\ .__/ \__,_|\__|
//                                  |_| XML parser
//
//    Copyright (c) 1997-2000 Thai Open Source Software Center Ltd
//    Copyright (c) 2000      Clark Cooper <coopercc@users.sourceforge.net>
//    Copyright (c) 2000-2005 Fred L. Drake, Jr. <fdrake@users.sourceforge.net>
//    Copyright (c) 2001-2002 Greg Stein <gstein@users.sourceforge.net>
//    Copyright (c) 2002-2016 Karl Waclawek <karl@waclawek.net>
//    Copyright (c) 2016-2026 Sebastian Pipping <sebastian@pipping.org>
//    Copyright (c) 2016      Cristian Rodríguez <crrodriguez@opensuse.org>
//    Copyright (c) 2016      Thomas Beutlich <tc@tbeu.de>
//    Copyright (c) 2017      Rhodri James <rhodri@wildebeest.org.uk>
//    Copyright (c) 2022      Thijs Schreijer <thijs@thijsschreijer.nl>
//    Copyright (c) 2023      Hanno Böck <hanno@gentoo.org>
//    Copyright (c) 2023      Sony Corporation / Snild Dolkow <snild@sony.com>
//    Copyright (c) 2024      Taichi Haradaguchi <20001722@ymail.ne.jp>
//    Copyright (c) 2025      Matthew Fernandez <matthew.fernandez@gmail.com>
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

type byteType byte

const (
	XML_TOK_TRAILING_RSQB = -5
	XML_TOK_NONE          = -4
	XML_TOK_TRAILING_CR   = -3
	XML_TOK_PARTIAL_CHAR  = -2
	XML_TOK_PARTIAL       = -1
	XML_TOK_INVALID       = 0

	XML_TOK_START_TAG_WITH_ATTS     = 1
	XML_TOK_START_TAG_NO_ATTS       = 2
	XML_TOK_EMPTY_ELEMENT_WITH_ATTS = 3
	XML_TOK_EMPTY_ELEMENT_NO_ATTS   = 4
	XML_TOK_END_TAG                 = 5
	XML_TOK_DATA_CHARS              = 6
	XML_TOK_DATA_NEWLINE            = 7
	XML_TOK_CDATA_SECT_OPEN         = 8
	XML_TOK_ENTITY_REF              = 9
	XML_TOK_CHAR_REF                = 10
	XML_TOK_PI                      = 11
	XML_TOK_XML_DECL                = 12
	XML_TOK_COMMENT                 = 13
	XML_TOK_BOM                     = 14
	XML_TOK_PROLOG_S                = 15
	XML_TOK_DECL_OPEN               = 16
	XML_TOK_DECL_CLOSE              = 17
	XML_TOK_NAME                    = 18
	XML_TOK_NMTOKEN                 = 19
	XML_TOK_POUND_NAME              = 20
	XML_TOK_OR                      = 21
	XML_TOK_PERCENT                 = 22
	XML_TOK_OPEN_PAREN              = 23
	XML_TOK_CLOSE_PAREN             = 24
	XML_TOK_OPEN_BRACKET            = 25
	XML_TOK_CLOSE_BRACKET           = 26
	XML_TOK_LITERAL                 = 27
	XML_TOK_PARAM_ENTITY_REF        = 28
	XML_TOK_INSTANCE_START          = 29
	XML_TOK_NAME_QUESTION           = 30
	XML_TOK_NAME_ASTERISK           = 31
	XML_TOK_NAME_PLUS               = 32
	XML_TOK_COND_SECT_OPEN          = 33
	XML_TOK_COND_SECT_CLOSE         = 34
	XML_TOK_CLOSE_PAREN_QUESTION    = 35
	XML_TOK_CLOSE_PAREN_ASTERISK    = 36
	XML_TOK_CLOSE_PAREN_PLUS        = 37
	XML_TOK_COMMA                   = 38
	XML_TOK_ATTRIBUTE_VALUE_S       = 39
	XML_TOK_CDATA_SECT_CLOSE        = 40
	XML_TOK_PREFIXED_NAME           = 41
	XML_TOK_IGNORE_SECT             = 42
)

const (
	XML_N_STATES             = 4
	XML_PROLOG_STATE         = 0
	XML_CONTENT_STATE        = 1
	XML_CDATA_SECTION_STATE  = 2
	XML_IGNORE_SECTION_STATE = 3

	XML_N_LITERAL_TYPES         = 2
	XML_ATTRIBUTE_VALUE_LITERAL = 0
	XML_ENTITY_VALUE_LITERAL    = 1

	XML_UTF8_ENCODE_MAX  = 4
	XML_UTF16_ENCODE_MAX = 2
)

type XMLError int

const (
	XML_ERROR_NONE XMLError = iota
	XML_ERROR_NO_MEMORY
	XML_ERROR_SYNTAX
	XML_ERROR_NO_ELEMENTS
	XML_ERROR_INVALID_TOKEN
	XML_ERROR_UNCLOSED_TOKEN
	XML_ERROR_PARTIAL_CHAR
	XML_ERROR_TAG_MISMATCH
	XML_ERROR_DUPLICATE_ATTRIBUTE
	XML_ERROR_JUNK_AFTER_DOC_ELEMENT
	XML_ERROR_PARAM_ENTITY_REF
	XML_ERROR_UNDEFINED_ENTITY
	XML_ERROR_RECURSIVE_ENTITY_REF
	XML_ERROR_ASYNC_ENTITY
	XML_ERROR_BAD_CHAR_REF
	XML_ERROR_BINARY_ENTITY_REF
	XML_ERROR_ATTRIBUTE_EXTERNAL_ENTITY_REF
	XML_ERROR_MISPLACED_XML_PI
	XML_ERROR_UNKNOWN_ENCODING
	XML_ERROR_INCORRECT_ENCODING
	XML_ERROR_UNCLOSED_CDATA_SECTION
	XML_ERROR_EXTERNAL_ENTITY_HANDLING
	XML_ERROR_NOT_STANDALONE
	XML_ERROR_UNEXPECTED_STATE
	XML_ERROR_ENTITY_DECLARED_IN_PE
	XML_ERROR_FEATURE_REQUIRES_XML_DTD
	XML_ERROR_CANT_CHANGE_FEATURE_ONCE_PARSING
	XML_ERROR_UNBOUND_PREFIX
	XML_ERROR_UNDECLARING_PREFIX
	XML_ERROR_INCOMPLETE_PE
	XML_ERROR_XML_DECL
	XML_ERROR_TEXT_DECL
	XML_ERROR_PUBLICID
	XML_ERROR_SUSPENDED
	XML_ERROR_NOT_SUSPENDED
	XML_ERROR_ABORTED
	XML_ERROR_FINISHED
	XML_ERROR_SUSPEND_PE
	XML_ERROR_RESERVED_PREFIX_XML
	XML_ERROR_RESERVED_PREFIX_XMLNS
	XML_ERROR_RESERVED_NAMESPACE_URI
	XML_ERROR_INVALID_ARGUMENT
	XML_ERROR_NO_BUFFER
	XML_ERROR_AMPLIFICATION_LIMIT_BREACH
	XML_ERROR_NOT_STARTED
)

type XMLStatus int

const (
	XML_STATUS_ERROR     XMLStatus = 0
	XML_STATUS_OK        XMLStatus = 1
	XML_STATUS_SUSPENDED XMLStatus = 2
)

type XMLBool byte

const (
	XML_FALSE XMLBool = 0
	XML_TRUE  XMLBool = 1
)

type XMLContentType int

const (
	XML_CTYPE_EMPTY XMLContentType = 1 + iota
	XML_CTYPE_ANY
	XML_CTYPE_MIXED
	XML_CTYPE_NAME
	XML_CTYPE_CHOICE
	XML_CTYPE_SEQ
)

type XMLContentQuant int

const (
	XML_CQUANT_NONE XMLContentQuant = iota
	XML_CQUANT_OPT
	XML_CQUANT_REP
	XML_CQUANT_PLUS
)

// XMLContent is expat's XML_Content tree. Unlike the C structure its nodes
// are owned by the tree and do not have to be freed by the caller.
type XMLContent struct {
	Type        XMLContentType
	Quant       XMLContentQuant
	Name        string
	Numchildren int
	Children    []*XMLContent
}

type XMLParamEntityParsing int

const (
	XML_PARAM_ENTITY_PARSING_NEVER XMLParamEntityParsing = iota
	XML_PARAM_ENTITY_PARSING_UNLESS_STANDALONE
	XML_PARAM_ENTITY_PARSING_ALWAYS
)

type XMLParsingStatus int

const (
	XML_INITIALIZED XMLParsingStatus = iota
	XML_PARSING
	XML_FINISHED
	XML_SUSPENDED
)

type position struct {
	lineNumber   uint64
	columnNumber uint64
}

type xmlAttribute struct {
	name       int
	valuePtr   int
	valueEnd   int
	normalized bool
}

type xmlConvertResult int

const (
	XML_CONVERT_COMPLETED xmlConvertResult = iota
	XML_CONVERT_INPUT_INCOMPLETE
	XML_CONVERT_OUTPUT_EXHAUSTED
)

const (
	XML_MAJOR_VERSION = 2
	XML_MINOR_VERSION = 11
	XML_MICRO_VERSION = 0
)

// Expat version numbers of the vendored expat 2.11.0.
const (
	XMLMajorVersion = 2
	XMLMinorVersion = 11
	XMLMicroVersion = 0
)

// XMLPropError is enum XML_Prop_Error: the result of the XML_Get/SetProperty*
// functions (added in expat 2.9.0).
type XMLPropError int

const (
	XML_PROP_ERROR_NONE XMLPropError = 0 // i.e. success

	XML_PROP_ERROR_INVALID_KEY   XMLPropError = 1 // i.e. the property is not known at all
	XML_PROP_ERROR_INVALID_TYPE  XMLPropError = 2 // i.e. the property is known but expects a different type
	XML_PROP_ERROR_INVALID_VALUE XMLPropError = 3 // i.e. the value is invalid (with a setter function)

	XML_PROP_ERROR_PARSER_NULL     XMLPropError = 4 // i.e. the parser argument is nil
	XML_PROP_ERROR_PARSER_NOT_ROOT XMLPropError = 5 // i.e. the parser is a subparser, not a root parser
)

// XMLParserProperty is enum XML_Parser_Property (added in expat 2.9.0).
type XMLParserProperty int

const (
	XML_PROP_ALLOC_TRACKER_ACTIVATION_THRESHOLD   XMLParserProperty = 1 // of type uint64
	XML_PROP_ALLOC_TRACKER_MAXIMUM_AMPLIFICATION  XMLParserProperty = 2 // of type double
	XML_PROP_BILLION_LAUGHS_ACTIVATION_THRESHOLD  XMLParserProperty = 3 // of type uint64
	XML_PROP_BILLION_LAUGHS_MAXIMUM_AMPLIFICATION XMLParserProperty = 4 // of type double
	XML_PROP_REPARSE_DEFERRAL_ENABLED             XMLParserProperty = 5 // of type bool
)

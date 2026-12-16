// Go translation of CPython 3.14.6 Modules/expat/xmlrole.c and xmlrole.h.
// Input pointers are offsets in data. See COPYING.

// The notice of Modules/expat/xmlrole.c:
//                             __  __            _
//                          ___\ \/ /_ __   __ _| |_
//                         / _ \\  /| '_ \ / _` | __|
//                        |  __//  \| |_) | (_| | |_
//                         \___/_/\_\ .__/ \__,_|\__|
//                                  |_| XML parser
//
//    Copyright (c) 1997-2000 Thai Open Source Software Center Ltd
//    Copyright (c) 2000      Clark Cooper <coopercc@users.sourceforge.net>
//    Copyright (c) 2002      Greg Stein <gstein@users.sourceforge.net>
//    Copyright (c) 2002-2006 Karl Waclawek <karl@waclawek.net>
//    Copyright (c) 2002-2003 Fred L. Drake, Jr. <fdrake@users.sourceforge.net>
//    Copyright (c) 2005-2009 Steven Solie <steven@solie.ca>
//    Copyright (c) 2016-2023 Sebastian Pipping <sebastian@pipping.org>
//    Copyright (c) 2017      Rhodri James <rhodri@wildebeest.org.uk>
//    Copyright (c) 2019      David Loffredo <loffredo@steptools.com>
//    Copyright (c) 2021      Donghee Na <donghee.na@python.org>
//    Copyright (c) 2025      Alfonso Gregory <gfunni234@gmail.com>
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

const (
	XML_ROLE_ERROR = -1
	XML_ROLE_NONE  = iota - 1
	XML_ROLE_XML_DECL
	XML_ROLE_INSTANCE_START
	XML_ROLE_DOCTYPE_NONE
	XML_ROLE_DOCTYPE_NAME
	XML_ROLE_DOCTYPE_SYSTEM_ID
	XML_ROLE_DOCTYPE_PUBLIC_ID
	XML_ROLE_DOCTYPE_INTERNAL_SUBSET
	XML_ROLE_DOCTYPE_CLOSE
	XML_ROLE_GENERAL_ENTITY_NAME
	XML_ROLE_PARAM_ENTITY_NAME
	XML_ROLE_ENTITY_NONE
	XML_ROLE_ENTITY_VALUE
	XML_ROLE_ENTITY_SYSTEM_ID
	XML_ROLE_ENTITY_PUBLIC_ID
	XML_ROLE_ENTITY_COMPLETE
	XML_ROLE_ENTITY_NOTATION_NAME
	XML_ROLE_NOTATION_NONE
	XML_ROLE_NOTATION_NAME
	XML_ROLE_NOTATION_SYSTEM_ID
	XML_ROLE_NOTATION_NO_SYSTEM_ID
	XML_ROLE_NOTATION_PUBLIC_ID
	XML_ROLE_ATTRIBUTE_NAME
	XML_ROLE_ATTRIBUTE_TYPE_CDATA
	XML_ROLE_ATTRIBUTE_TYPE_ID
	XML_ROLE_ATTRIBUTE_TYPE_IDREF
	XML_ROLE_ATTRIBUTE_TYPE_IDREFS
	XML_ROLE_ATTRIBUTE_TYPE_ENTITY
	XML_ROLE_ATTRIBUTE_TYPE_ENTITIES
	XML_ROLE_ATTRIBUTE_TYPE_NMTOKEN
	XML_ROLE_ATTRIBUTE_TYPE_NMTOKENS
	XML_ROLE_ATTRIBUTE_ENUM_VALUE
	XML_ROLE_ATTRIBUTE_NOTATION_VALUE
	XML_ROLE_ATTLIST_NONE
	XML_ROLE_ATTLIST_ELEMENT_NAME
	XML_ROLE_IMPLIED_ATTRIBUTE_VALUE
	XML_ROLE_REQUIRED_ATTRIBUTE_VALUE
	XML_ROLE_DEFAULT_ATTRIBUTE_VALUE
	XML_ROLE_FIXED_ATTRIBUTE_VALUE
	XML_ROLE_ELEMENT_NONE
	XML_ROLE_ELEMENT_NAME
	XML_ROLE_CONTENT_ANY
	XML_ROLE_CONTENT_EMPTY
	XML_ROLE_CONTENT_PCDATA
	XML_ROLE_GROUP_OPEN
	XML_ROLE_GROUP_CLOSE
	XML_ROLE_GROUP_CLOSE_REP
	XML_ROLE_GROUP_CLOSE_OPT
	XML_ROLE_GROUP_CLOSE_PLUS
	XML_ROLE_GROUP_CHOICE
	XML_ROLE_GROUP_SEQUENCE
	XML_ROLE_CONTENT_ELEMENT
	XML_ROLE_CONTENT_ELEMENT_REP
	XML_ROLE_CONTENT_ELEMENT_OPT
	XML_ROLE_CONTENT_ELEMENT_PLUS
	XML_ROLE_PI
	XML_ROLE_COMMENT
	XML_ROLE_TEXT_DECL
	XML_ROLE_IGNORE_SECT
	XML_ROLE_INNER_PARAM_ENTITY_REF
	XML_ROLE_PARAM_ENTITY_REF
)

type prologHandler func(state *prologState, tok int, data []byte, ptr, end int, enc *encoding) int

type prologState struct {
	handler        prologHandler
	level          uint
	roleNone       int
	includeLevel   uint
	documentEntity bool
	inEntityValue  bool
}

func (s *prologState) tokenRole(tok int, data []byte, ptr, end int, enc *encoding) int {
	return s.handler(s, tok, data, ptr, end, enc)
}

func xmlPrologStateInit(s *prologState) {
	s.handler = prolog0
	s.documentEntity = true
	s.includeLevel = 0
	s.inEntityValue = false
}

func xmlPrologStateInitExternalEntity(s *prologState) {
	s.handler = externalSubset0
	s.documentEntity = false
	s.includeLevel = 0
}

func setTopLevel(s *prologState) {
	if s.documentEntity {
		s.handler = internalSubset
	} else {
		s.handler = externalSubset1
	}
}

func kw(enc *encoding, data []byte, ptr, end int, s string) bool {
	return nameMatchesASCII(enc, data, ptr, end, s)
}

func prolog0(s *prologState, tok int, data []byte, ptr, end int, enc *encoding) int {
	switch tok {
	case XML_TOK_PROLOG_S:
		s.handler = prolog1
		return XML_ROLE_NONE
	case XML_TOK_XML_DECL:
		s.handler = prolog1
		return XML_ROLE_XML_DECL
	case XML_TOK_PI:
		s.handler = prolog1
		return XML_ROLE_PI
	case XML_TOK_COMMENT:
		s.handler = prolog1
		return XML_ROLE_COMMENT
	case XML_TOK_BOM:
		return XML_ROLE_NONE
	case XML_TOK_DECL_OPEN:
		if !kw(enc, data, ptr+2*enc.minBytesPerChar, end, "DOCTYPE") {
			break
		}
		s.handler = doctype0
		return XML_ROLE_DOCTYPE_NONE
	case XML_TOK_INSTANCE_START:
		s.handler = roleError
		return XML_ROLE_INSTANCE_START
	}
	return roleCommon(s, tok)
}

func prolog1(s *prologState, tok int, data []byte, ptr, end int, enc *encoding) int {
	switch tok {
	case XML_TOK_PROLOG_S:
		return XML_ROLE_NONE
	case XML_TOK_PI:
		return XML_ROLE_PI
	case XML_TOK_COMMENT:
		return XML_ROLE_COMMENT
	case XML_TOK_BOM:
		return XML_ROLE_NONE
	case XML_TOK_DECL_OPEN:
		if !kw(enc, data, ptr+2*enc.minBytesPerChar, end, "DOCTYPE") {
			break
		}
		s.handler = doctype0
		return XML_ROLE_DOCTYPE_NONE
	case XML_TOK_INSTANCE_START:
		s.handler = roleError
		return XML_ROLE_INSTANCE_START
	}
	return roleCommon(s, tok)
}

func prolog2(s *prologState, tok int, data []byte, ptr, end int, enc *encoding) int {
	switch tok {
	case XML_TOK_PROLOG_S:
		return XML_ROLE_NONE
	case XML_TOK_PI:
		return XML_ROLE_PI
	case XML_TOK_COMMENT:
		return XML_ROLE_COMMENT
	case XML_TOK_INSTANCE_START:
		s.handler = roleError
		return XML_ROLE_INSTANCE_START
	}
	return roleCommon(s, tok)
}

func doctype0(s *prologState, tok int, data []byte, ptr, end int, enc *encoding) int {
	switch tok {
	case XML_TOK_PROLOG_S:
		return XML_ROLE_DOCTYPE_NONE
	case XML_TOK_NAME, XML_TOK_PREFIXED_NAME:
		s.handler = doctype1
		return XML_ROLE_DOCTYPE_NAME
	}
	return roleCommon(s, tok)
}

func doctype1(s *prologState, tok int, data []byte, ptr, end int, enc *encoding) int {
	switch tok {
	case XML_TOK_PROLOG_S:
		return XML_ROLE_DOCTYPE_NONE
	case XML_TOK_OPEN_BRACKET:
		s.handler = internalSubset
		return XML_ROLE_DOCTYPE_INTERNAL_SUBSET
	case XML_TOK_DECL_CLOSE:
		s.handler = prolog2
		return XML_ROLE_DOCTYPE_CLOSE
	case XML_TOK_NAME:
		if kw(enc, data, ptr, end, "SYSTEM") {
			s.handler = doctype3
			return XML_ROLE_DOCTYPE_NONE
		}
		if kw(enc, data, ptr, end, "PUBLIC") {
			s.handler = doctype2
			return XML_ROLE_DOCTYPE_NONE
		}
	}
	return roleCommon(s, tok)
}

func doctype2(s *prologState, tok int, data []byte, ptr, end int, enc *encoding) int {
	switch tok {
	case XML_TOK_PROLOG_S:
		return XML_ROLE_DOCTYPE_NONE
	case XML_TOK_LITERAL:
		s.handler = doctype3
		return XML_ROLE_DOCTYPE_PUBLIC_ID
	}
	return roleCommon(s, tok)
}

func doctype3(s *prologState, tok int, data []byte, ptr, end int, enc *encoding) int {
	switch tok {
	case XML_TOK_PROLOG_S:
		return XML_ROLE_DOCTYPE_NONE
	case XML_TOK_LITERAL:
		s.handler = doctype4
		return XML_ROLE_DOCTYPE_SYSTEM_ID
	}
	return roleCommon(s, tok)
}

func doctype4(s *prologState, tok int, data []byte, ptr, end int, enc *encoding) int {
	switch tok {
	case XML_TOK_PROLOG_S:
		return XML_ROLE_DOCTYPE_NONE
	case XML_TOK_OPEN_BRACKET:
		s.handler = internalSubset
		return XML_ROLE_DOCTYPE_INTERNAL_SUBSET
	case XML_TOK_DECL_CLOSE:
		s.handler = prolog2
		return XML_ROLE_DOCTYPE_CLOSE
	}
	return roleCommon(s, tok)
}

func doctype5(s *prologState, tok int, data []byte, ptr, end int, enc *encoding) int {
	switch tok {
	case XML_TOK_PROLOG_S:
		return XML_ROLE_DOCTYPE_NONE
	case XML_TOK_DECL_CLOSE:
		s.handler = prolog2
		return XML_ROLE_DOCTYPE_CLOSE
	}
	return roleCommon(s, tok)
}

func internalSubset(s *prologState, tok int, data []byte, ptr, end int, enc *encoding) int {
	switch tok {
	case XML_TOK_PROLOG_S:
		return XML_ROLE_NONE
	case XML_TOK_DECL_OPEN:
		if kw(enc, data, ptr+2*enc.minBytesPerChar, end, "ENTITY") {
			s.handler = entity0
			return XML_ROLE_ENTITY_NONE
		}
		if kw(enc, data, ptr+2*enc.minBytesPerChar, end, "ATTLIST") {
			s.handler = attlist0
			return XML_ROLE_ATTLIST_NONE
		}
		if kw(enc, data, ptr+2*enc.minBytesPerChar, end, "ELEMENT") {
			s.handler = element0
			return XML_ROLE_ELEMENT_NONE
		}
		if kw(enc, data, ptr+2*enc.minBytesPerChar, end, "NOTATION") {
			s.handler = notation0
			return XML_ROLE_NOTATION_NONE
		}
	case XML_TOK_PI:
		return XML_ROLE_PI
	case XML_TOK_COMMENT:
		return XML_ROLE_COMMENT
	case XML_TOK_PARAM_ENTITY_REF:
		return XML_ROLE_PARAM_ENTITY_REF
	case XML_TOK_CLOSE_BRACKET:
		s.handler = doctype5
		return XML_ROLE_DOCTYPE_NONE
	case XML_TOK_NONE:
		return XML_ROLE_NONE
	}
	return roleCommon(s, tok)
}

func externalSubset0(s *prologState, tok int, data []byte, ptr, end int, enc *encoding) int {
	s.handler = externalSubset1
	if tok == XML_TOK_XML_DECL {
		return XML_ROLE_TEXT_DECL
	}
	return externalSubset1(s, tok, data, ptr, end, enc)
}

func externalSubset1(s *prologState, tok int, data []byte, ptr, end int, enc *encoding) int {
	switch tok {
	case XML_TOK_COND_SECT_OPEN:
		s.handler = condSect0
		return XML_ROLE_NONE
	case XML_TOK_COND_SECT_CLOSE:
		if s.includeLevel == 0 {
			break
		}
		s.includeLevel--
		return XML_ROLE_NONE
	case XML_TOK_PROLOG_S:
		return XML_ROLE_NONE
	case XML_TOK_CLOSE_BRACKET:
	case XML_TOK_NONE:
		if s.includeLevel != 0 {
			break
		}
		return XML_ROLE_NONE
	default:
		return internalSubset(s, tok, data, ptr, end, enc)
	}
	return roleCommon(s, tok)
}

func entity0(s *prologState, tok int, data []byte, ptr, end int, enc *encoding) int {
	switch tok {
	case XML_TOK_PROLOG_S:
		return XML_ROLE_ENTITY_NONE
	case XML_TOK_PERCENT:
		s.handler = entity1
		return XML_ROLE_ENTITY_NONE
	case XML_TOK_NAME:
		s.handler = entity2
		return XML_ROLE_GENERAL_ENTITY_NAME
	}
	return roleCommon(s, tok)
}

func entity1(s *prologState, tok int, data []byte, ptr, end int, enc *encoding) int {
	switch tok {
	case XML_TOK_PROLOG_S:
		return XML_ROLE_ENTITY_NONE
	case XML_TOK_NAME:
		s.handler = entity7
		return XML_ROLE_PARAM_ENTITY_NAME
	}
	return roleCommon(s, tok)
}

func entity2(s *prologState, tok int, data []byte, ptr, end int, enc *encoding) int {
	switch tok {
	case XML_TOK_PROLOG_S:
		return XML_ROLE_ENTITY_NONE
	case XML_TOK_NAME:
		if kw(enc, data, ptr, end, "SYSTEM") {
			s.handler = entity4
			return XML_ROLE_ENTITY_NONE
		}
		if kw(enc, data, ptr, end, "PUBLIC") {
			s.handler = entity3
			return XML_ROLE_ENTITY_NONE
		}
	case XML_TOK_LITERAL:
		s.handler = declClose
		s.roleNone = XML_ROLE_ENTITY_NONE
		return XML_ROLE_ENTITY_VALUE
	}
	return roleCommon(s, tok)
}

func entity3(s *prologState, tok int, data []byte, ptr, end int, enc *encoding) int {
	if tok == XML_TOK_PROLOG_S {
		return XML_ROLE_ENTITY_NONE
	}
	if tok == XML_TOK_LITERAL {
		s.handler = entity4
		return XML_ROLE_ENTITY_PUBLIC_ID
	}
	return roleCommon(s, tok)
}

func entity4(s *prologState, tok int, data []byte, ptr, end int, enc *encoding) int {
	if tok == XML_TOK_PROLOG_S {
		return XML_ROLE_ENTITY_NONE
	}
	if tok == XML_TOK_LITERAL {
		s.handler = entity5
		return XML_ROLE_ENTITY_SYSTEM_ID
	}
	return roleCommon(s, tok)
}

func entity5(s *prologState, tok int, data []byte, ptr, end int, enc *encoding) int {
	switch tok {
	case XML_TOK_PROLOG_S:
		return XML_ROLE_ENTITY_NONE
	case XML_TOK_DECL_CLOSE:
		setTopLevel(s)
		return XML_ROLE_ENTITY_COMPLETE
	case XML_TOK_NAME:
		if kw(enc, data, ptr, end, "NDATA") {
			s.handler = entity6
			return XML_ROLE_ENTITY_NONE
		}
	}
	return roleCommon(s, tok)
}

func entity6(s *prologState, tok int, data []byte, ptr, end int, enc *encoding) int {
	if tok == XML_TOK_PROLOG_S {
		return XML_ROLE_ENTITY_NONE
	}
	if tok == XML_TOK_NAME {
		s.handler = declClose
		s.roleNone = XML_ROLE_ENTITY_NONE
		return XML_ROLE_ENTITY_NOTATION_NAME
	}
	return roleCommon(s, tok)
}

func entity7(s *prologState, tok int, data []byte, ptr, end int, enc *encoding) int {
	switch tok {
	case XML_TOK_PROLOG_S:
		return XML_ROLE_ENTITY_NONE
	case XML_TOK_NAME:
		if kw(enc, data, ptr, end, "SYSTEM") {
			s.handler = entity9
			return XML_ROLE_ENTITY_NONE
		}
		if kw(enc, data, ptr, end, "PUBLIC") {
			s.handler = entity8
			return XML_ROLE_ENTITY_NONE
		}
	case XML_TOK_LITERAL:
		s.handler = declClose
		s.roleNone = XML_ROLE_ENTITY_NONE
		return XML_ROLE_ENTITY_VALUE
	}
	return roleCommon(s, tok)
}

func entity8(s *prologState, tok int, data []byte, ptr, end int, enc *encoding) int {
	if tok == XML_TOK_PROLOG_S {
		return XML_ROLE_ENTITY_NONE
	}
	if tok == XML_TOK_LITERAL {
		s.handler = entity9
		return XML_ROLE_ENTITY_PUBLIC_ID
	}
	return roleCommon(s, tok)
}

func entity9(s *prologState, tok int, data []byte, ptr, end int, enc *encoding) int {
	if tok == XML_TOK_PROLOG_S {
		return XML_ROLE_ENTITY_NONE
	}
	if tok == XML_TOK_LITERAL {
		s.handler = entity10
		return XML_ROLE_ENTITY_SYSTEM_ID
	}
	return roleCommon(s, tok)
}

func entity10(s *prologState, tok int, data []byte, ptr, end int, enc *encoding) int {
	if tok == XML_TOK_PROLOG_S {
		return XML_ROLE_ENTITY_NONE
	}
	if tok == XML_TOK_DECL_CLOSE {
		setTopLevel(s)
		return XML_ROLE_ENTITY_COMPLETE
	}
	return roleCommon(s, tok)
}

func notation0(s *prologState, tok int, data []byte, ptr, end int, enc *encoding) int {
	if tok == XML_TOK_PROLOG_S {
		return XML_ROLE_NOTATION_NONE
	}
	if tok == XML_TOK_NAME {
		s.handler = notation1
		return XML_ROLE_NOTATION_NAME
	}
	return roleCommon(s, tok)
}

func notation1(s *prologState, tok int, data []byte, ptr, end int, enc *encoding) int {
	switch tok {
	case XML_TOK_PROLOG_S:
		return XML_ROLE_NOTATION_NONE
	case XML_TOK_NAME:
		if kw(enc, data, ptr, end, "SYSTEM") {
			s.handler = notation3
			return XML_ROLE_NOTATION_NONE
		}
		if kw(enc, data, ptr, end, "PUBLIC") {
			s.handler = notation2
			return XML_ROLE_NOTATION_NONE
		}
	}
	return roleCommon(s, tok)
}

func notation2(s *prologState, tok int, data []byte, ptr, end int, enc *encoding) int {
	if tok == XML_TOK_PROLOG_S {
		return XML_ROLE_NOTATION_NONE
	}
	if tok == XML_TOK_LITERAL {
		s.handler = notation4
		return XML_ROLE_NOTATION_PUBLIC_ID
	}
	return roleCommon(s, tok)
}

func notation3(s *prologState, tok int, data []byte, ptr, end int, enc *encoding) int {
	if tok == XML_TOK_PROLOG_S {
		return XML_ROLE_NOTATION_NONE
	}
	if tok == XML_TOK_LITERAL {
		s.handler = declClose
		s.roleNone = XML_ROLE_NOTATION_NONE
		return XML_ROLE_NOTATION_SYSTEM_ID
	}
	return roleCommon(s, tok)
}

func notation4(s *prologState, tok int, data []byte, ptr, end int, enc *encoding) int {
	switch tok {
	case XML_TOK_PROLOG_S:
		return XML_ROLE_NOTATION_NONE
	case XML_TOK_LITERAL:
		s.handler = declClose
		s.roleNone = XML_ROLE_NOTATION_NONE
		return XML_ROLE_NOTATION_SYSTEM_ID
	case XML_TOK_DECL_CLOSE:
		setTopLevel(s)
		return XML_ROLE_NOTATION_NO_SYSTEM_ID
	}
	return roleCommon(s, tok)
}

func attlist0(s *prologState, tok int, data []byte, ptr, end int, enc *encoding) int {
	if tok == XML_TOK_PROLOG_S {
		return XML_ROLE_ATTLIST_NONE
	}
	if tok == XML_TOK_NAME || tok == XML_TOK_PREFIXED_NAME {
		s.handler = attlist1
		return XML_ROLE_ATTLIST_ELEMENT_NAME
	}
	return roleCommon(s, tok)
}

func attlist1(s *prologState, tok int, data []byte, ptr, end int, enc *encoding) int {
	switch tok {
	case XML_TOK_PROLOG_S:
		return XML_ROLE_ATTLIST_NONE
	case XML_TOK_DECL_CLOSE:
		setTopLevel(s)
		return XML_ROLE_ATTLIST_NONE
	case XML_TOK_NAME, XML_TOK_PREFIXED_NAME:
		s.handler = attlist2
		return XML_ROLE_ATTRIBUTE_NAME
	}
	return roleCommon(s, tok)
}

func attlist2(s *prologState, tok int, data []byte, ptr, end int, enc *encoding) int {
	switch tok {
	case XML_TOK_PROLOG_S:
		return XML_ROLE_ATTLIST_NONE
	case XML_TOK_NAME:
		types := []string{"CDATA", "ID", "IDREF", "IDREFS", "ENTITY", "ENTITIES", "NMTOKEN", "NMTOKENS"}
		for i, typ := range types {
			if kw(enc, data, ptr, end, typ) {
				s.handler = attlist8
				return XML_ROLE_ATTRIBUTE_TYPE_CDATA + i
			}
		}
		if kw(enc, data, ptr, end, "NOTATION") {
			s.handler = attlist5
			return XML_ROLE_ATTLIST_NONE
		}
	case XML_TOK_OPEN_PAREN:
		s.handler = attlist3
		return XML_ROLE_ATTLIST_NONE
	}
	return roleCommon(s, tok)
}

func attlist3(s *prologState, tok int, data []byte, ptr, end int, enc *encoding) int {
	if tok == XML_TOK_PROLOG_S {
		return XML_ROLE_ATTLIST_NONE
	}
	if tok == XML_TOK_NMTOKEN || tok == XML_TOK_NAME || tok == XML_TOK_PREFIXED_NAME {
		s.handler = attlist4
		return XML_ROLE_ATTRIBUTE_ENUM_VALUE
	}
	return roleCommon(s, tok)
}

func attlist4(s *prologState, tok int, data []byte, ptr, end int, enc *encoding) int {
	switch tok {
	case XML_TOK_PROLOG_S:
		return XML_ROLE_ATTLIST_NONE
	case XML_TOK_CLOSE_PAREN:
		s.handler = attlist8
		return XML_ROLE_ATTLIST_NONE
	case XML_TOK_OR:
		s.handler = attlist3
		return XML_ROLE_ATTLIST_NONE
	}
	return roleCommon(s, tok)
}

func attlist5(s *prologState, tok int, data []byte, ptr, end int, enc *encoding) int {
	if tok == XML_TOK_PROLOG_S {
		return XML_ROLE_ATTLIST_NONE
	}
	if tok == XML_TOK_OPEN_PAREN {
		s.handler = attlist6
		return XML_ROLE_ATTLIST_NONE
	}
	return roleCommon(s, tok)
}

func attlist6(s *prologState, tok int, data []byte, ptr, end int, enc *encoding) int {
	if tok == XML_TOK_PROLOG_S {
		return XML_ROLE_ATTLIST_NONE
	}
	if tok == XML_TOK_NAME {
		s.handler = attlist7
		return XML_ROLE_ATTRIBUTE_NOTATION_VALUE
	}
	return roleCommon(s, tok)
}

func attlist7(s *prologState, tok int, data []byte, ptr, end int, enc *encoding) int {
	switch tok {
	case XML_TOK_PROLOG_S:
		return XML_ROLE_ATTLIST_NONE
	case XML_TOK_CLOSE_PAREN:
		s.handler = attlist8
		return XML_ROLE_ATTLIST_NONE
	case XML_TOK_OR:
		s.handler = attlist6
		return XML_ROLE_ATTLIST_NONE
	}
	return roleCommon(s, tok)
}

func attlist8(s *prologState, tok int, data []byte, ptr, end int, enc *encoding) int {
	switch tok {
	case XML_TOK_PROLOG_S:
		return XML_ROLE_ATTLIST_NONE
	case XML_TOK_POUND_NAME:
		if kw(enc, data, ptr+enc.minBytesPerChar, end, "IMPLIED") {
			s.handler = attlist1
			return XML_ROLE_IMPLIED_ATTRIBUTE_VALUE
		}
		if kw(enc, data, ptr+enc.minBytesPerChar, end, "REQUIRED") {
			s.handler = attlist1
			return XML_ROLE_REQUIRED_ATTRIBUTE_VALUE
		}
		if kw(enc, data, ptr+enc.minBytesPerChar, end, "FIXED") {
			s.handler = attlist9
			return XML_ROLE_ATTLIST_NONE
		}
	case XML_TOK_LITERAL:
		s.handler = attlist1
		return XML_ROLE_DEFAULT_ATTRIBUTE_VALUE
	}
	return roleCommon(s, tok)
}

func attlist9(s *prologState, tok int, data []byte, ptr, end int, enc *encoding) int {
	if tok == XML_TOK_PROLOG_S {
		return XML_ROLE_ATTLIST_NONE
	}
	if tok == XML_TOK_LITERAL {
		s.handler = attlist1
		return XML_ROLE_FIXED_ATTRIBUTE_VALUE
	}
	return roleCommon(s, tok)
}

func element0(s *prologState, tok int, data []byte, ptr, end int, enc *encoding) int {
	if tok == XML_TOK_PROLOG_S {
		return XML_ROLE_ELEMENT_NONE
	}
	if tok == XML_TOK_NAME || tok == XML_TOK_PREFIXED_NAME {
		s.handler = element1
		return XML_ROLE_ELEMENT_NAME
	}
	return roleCommon(s, tok)
}

func element1(s *prologState, tok int, data []byte, ptr, end int, enc *encoding) int {
	switch tok {
	case XML_TOK_PROLOG_S:
		return XML_ROLE_ELEMENT_NONE
	case XML_TOK_NAME:
		if kw(enc, data, ptr, end, "EMPTY") {
			s.handler = declClose
			s.roleNone = XML_ROLE_ELEMENT_NONE
			return XML_ROLE_CONTENT_EMPTY
		}
		if kw(enc, data, ptr, end, "ANY") {
			s.handler = declClose
			s.roleNone = XML_ROLE_ELEMENT_NONE
			return XML_ROLE_CONTENT_ANY
		}
	case XML_TOK_OPEN_PAREN:
		s.handler = element2
		s.level = 1
		return XML_ROLE_GROUP_OPEN
	}
	return roleCommon(s, tok)
}

func element2(s *prologState, tok int, data []byte, ptr, end int, enc *encoding) int {
	switch tok {
	case XML_TOK_PROLOG_S:
		return XML_ROLE_ELEMENT_NONE
	case XML_TOK_POUND_NAME:
		if kw(enc, data, ptr+enc.minBytesPerChar, end, "PCDATA") {
			s.handler = element3
			return XML_ROLE_CONTENT_PCDATA
		}
	case XML_TOK_OPEN_PAREN:
		s.level = 2
		s.handler = element6
		return XML_ROLE_GROUP_OPEN
	case XML_TOK_NAME, XML_TOK_PREFIXED_NAME:
		s.handler = element7
		return XML_ROLE_CONTENT_ELEMENT
	case XML_TOK_NAME_QUESTION:
		s.handler = element7
		return XML_ROLE_CONTENT_ELEMENT_OPT
	case XML_TOK_NAME_ASTERISK:
		s.handler = element7
		return XML_ROLE_CONTENT_ELEMENT_REP
	case XML_TOK_NAME_PLUS:
		s.handler = element7
		return XML_ROLE_CONTENT_ELEMENT_PLUS
	}
	return roleCommon(s, tok)
}

func element3(s *prologState, tok int, data []byte, ptr, end int, enc *encoding) int {
	switch tok {
	case XML_TOK_PROLOG_S:
		return XML_ROLE_ELEMENT_NONE
	case XML_TOK_CLOSE_PAREN:
		s.handler = declClose
		s.roleNone = XML_ROLE_ELEMENT_NONE
		return XML_ROLE_GROUP_CLOSE
	case XML_TOK_CLOSE_PAREN_ASTERISK:
		s.handler = declClose
		s.roleNone = XML_ROLE_ELEMENT_NONE
		return XML_ROLE_GROUP_CLOSE_REP
	case XML_TOK_OR:
		s.handler = element4
		return XML_ROLE_ELEMENT_NONE
	}
	return roleCommon(s, tok)
}

func element4(s *prologState, tok int, data []byte, ptr, end int, enc *encoding) int {
	if tok == XML_TOK_PROLOG_S {
		return XML_ROLE_ELEMENT_NONE
	}
	if tok == XML_TOK_NAME || tok == XML_TOK_PREFIXED_NAME {
		s.handler = element5
		return XML_ROLE_CONTENT_ELEMENT
	}
	return roleCommon(s, tok)
}

func element5(s *prologState, tok int, data []byte, ptr, end int, enc *encoding) int {
	switch tok {
	case XML_TOK_PROLOG_S:
		return XML_ROLE_ELEMENT_NONE
	case XML_TOK_CLOSE_PAREN_ASTERISK:
		s.handler = declClose
		s.roleNone = XML_ROLE_ELEMENT_NONE
		return XML_ROLE_GROUP_CLOSE_REP
	case XML_TOK_OR:
		s.handler = element4
		return XML_ROLE_ELEMENT_NONE
	}
	return roleCommon(s, tok)
}

func element6(s *prologState, tok int, data []byte, ptr, end int, enc *encoding) int {
	switch tok {
	case XML_TOK_PROLOG_S:
		return XML_ROLE_ELEMENT_NONE
	case XML_TOK_OPEN_PAREN:
		s.level++
		return XML_ROLE_GROUP_OPEN
	case XML_TOK_NAME, XML_TOK_PREFIXED_NAME:
		s.handler = element7
		return XML_ROLE_CONTENT_ELEMENT
	case XML_TOK_NAME_QUESTION:
		s.handler = element7
		return XML_ROLE_CONTENT_ELEMENT_OPT
	case XML_TOK_NAME_ASTERISK:
		s.handler = element7
		return XML_ROLE_CONTENT_ELEMENT_REP
	case XML_TOK_NAME_PLUS:
		s.handler = element7
		return XML_ROLE_CONTENT_ELEMENT_PLUS
	}
	return roleCommon(s, tok)
}

func element7(s *prologState, tok int, data []byte, ptr, end int, enc *encoding) int {
	switch tok {
	case XML_TOK_PROLOG_S:
		return XML_ROLE_ELEMENT_NONE
	case XML_TOK_CLOSE_PAREN:
		s.level--
		if s.level == 0 {
			s.handler = declClose
			s.roleNone = XML_ROLE_ELEMENT_NONE
		}
		return XML_ROLE_GROUP_CLOSE
	case XML_TOK_CLOSE_PAREN_ASTERISK:
		s.level--
		if s.level == 0 {
			s.handler = declClose
			s.roleNone = XML_ROLE_ELEMENT_NONE
		}
		return XML_ROLE_GROUP_CLOSE_REP
	case XML_TOK_CLOSE_PAREN_QUESTION:
		s.level--
		if s.level == 0 {
			s.handler = declClose
			s.roleNone = XML_ROLE_ELEMENT_NONE
		}
		return XML_ROLE_GROUP_CLOSE_OPT
	case XML_TOK_CLOSE_PAREN_PLUS:
		s.level--
		if s.level == 0 {
			s.handler = declClose
			s.roleNone = XML_ROLE_ELEMENT_NONE
		}
		return XML_ROLE_GROUP_CLOSE_PLUS
	case XML_TOK_COMMA:
		s.handler = element6
		return XML_ROLE_GROUP_SEQUENCE
	case XML_TOK_OR:
		s.handler = element6
		return XML_ROLE_GROUP_CHOICE
	}
	return roleCommon(s, tok)
}

func condSect0(s *prologState, tok int, data []byte, ptr, end int, enc *encoding) int {
	switch tok {
	case XML_TOK_PROLOG_S:
		return XML_ROLE_NONE
	case XML_TOK_NAME:
		if kw(enc, data, ptr, end, "INCLUDE") {
			s.handler = condSect1
			return XML_ROLE_NONE
		}
		if kw(enc, data, ptr, end, "IGNORE") {
			s.handler = condSect2
			return XML_ROLE_NONE
		}
	}
	return roleCommon(s, tok)
}

func condSect1(s *prologState, tok int, data []byte, ptr, end int, enc *encoding) int {
	if tok == XML_TOK_PROLOG_S {
		return XML_ROLE_NONE
	}
	if tok == XML_TOK_OPEN_BRACKET {
		s.handler = externalSubset1
		s.includeLevel++
		return XML_ROLE_NONE
	}
	return roleCommon(s, tok)
}

func condSect2(s *prologState, tok int, data []byte, ptr, end int, enc *encoding) int {
	if tok == XML_TOK_PROLOG_S {
		return XML_ROLE_NONE
	}
	if tok == XML_TOK_OPEN_BRACKET {
		s.handler = externalSubset1
		return XML_ROLE_IGNORE_SECT
	}
	return roleCommon(s, tok)
}

func declClose(s *prologState, tok int, data []byte, ptr, end int, enc *encoding) int {
	switch tok {
	case XML_TOK_PROLOG_S:
		return s.roleNone
	case XML_TOK_DECL_CLOSE:
		setTopLevel(s)
		return s.roleNone
	}
	return roleCommon(s, tok)
}

func roleError(s *prologState, tok int, data []byte, ptr, end int, enc *encoding) int {
	return XML_ROLE_NONE
}

func roleCommon(s *prologState, tok int) int {
	if !s.documentEntity && tok == XML_TOK_PARAM_ENTITY_REF {
		return XML_ROLE_INNER_PARAM_ENTITY_REF
	}
	s.handler = roleError
	return XML_ROLE_ERROR
}

// Go translation of the entity expansion size analysis of CPython 3.15.3
// Modules/expat/entities.h and xmlparse.c: isPredefinedEntityName,
// isCDataCommentOrPIStart, scanEntityText and
// resolveEntityClosureExpandedSize. See COPYING.

// The notice of Modules/expat/xcs.c, entities.h and hash_table.h:
//                             __  __            _
//                          ___\ \/ /_ __   __ _| |_
//                         / _ \\  /| '_ \ / _` | __|
//                        |  __//  \| |_) | (_| | |_
//                         \___/_/\_\ .__/ \__,_|\__|
//                                  |_| XML parser
//
//    Copyright (c) 2022-2026 Sebastian Pipping <sebastian@pipping.org>
//    Licensed under the MIT license: see COPYING.
//    SPDX-License-Identifier: MIT

package expat

// entityScanResult is enum EntityScanResult: how a scanEntityText call ended.
type entityScanResult int

const (
	// entityScanComplete: reached end of text; *expandedSize is final.
	entityScanComplete entityScanResult = iota
	// entityScanBlocked: stopped at a defined entity whose expanded size has
	// not been computed yet; *blockerOut names the entity whose size to
	// compute first.
	entityScanBlocked
	// entityScanOverflow: the expanded size would exceed the 64-bit count;
	// callers must abort parsing.
	entityScanOverflow
)

const maxBigCount = ^uint64(0)

// isPredefinedEntityName checks name for being a predefined entity (one of
// "amp", "apos", "gt", "lt", "quot"). Similar in implementation to
// predefinedEntityName but operating on a name with an explicit length.
// Returns '&', '\”, '>', '<' or '"' for a match, or 0 for no match.
func isPredefinedEntityName(name []byte) int {
	switch len(name) {
	case 2:
		// Wanted: "lt" or "gt"
		if name[1] != 't' {
			break
		}
		switch name[0] {
		case 'l':
			return '<'
		case 'g':
			return '>'
		}
	case 3:
		// Wanted: "amp"
		if name[0] == 'a' && name[1] == 'm' && name[2] == 'p' {
			return '&'
		}
	case 4:
		// Wanted: "apos" or "quot"
		switch name[0] {
		case 'a':
			if name[1] == 'p' && name[2] == 'o' && name[3] == 's' {
				return '\''
			}
		case 'q':
			if name[1] == 'u' && name[2] == 'o' && name[3] == 't' {
				return '"'
			}
		}
	}
	return 0
}

var (
	cdataOpen    = []byte("<![CDATA[")
	cdataClose   = []byte("]]>")
	commentOpen  = []byte("<!--")
	commentClose = []byte("-->")
	piClose      = []byte("?>")
)

// isCDataCommentOrPIStart checks the text at pos for starting a CDATA
// section, a comment or processing instructions. Returns
// XML_TOK_CDATA_SECT_OPEN, XML_TOK_COMMENT or XML_TOK_PI for a match and
// XML_TOK_INVALID (0) for no match; only in the success case is the length of
// the token returned in openTextLen. The text has maxLen characters.
func isCDataCommentOrPIStart(pos []byte, maxLen int) (tok, openTextLen int) {
	if maxLen < 2 {
		return XML_TOK_INVALID, 0
	}
	if pos[0] != '<' {
		return XML_TOK_INVALID, 0
	}
	if pos[1] == '?' {
		return XML_TOK_PI, 2
	}
	if pos[1] != '!' {
		return XML_TOK_INVALID, 0
	}
	if maxLen >= len(cdataOpen) && string(pos[:len(cdataOpen)]) == string(cdataOpen) {
		return XML_TOK_CDATA_SECT_OPEN, len(cdataOpen)
	}
	if maxLen >= len(commentOpen) && string(pos[:len(commentOpen)]) == string(commentOpen) {
		return XML_TOK_COMMENT, len(commentOpen)
	}
	return XML_TOK_INVALID, 0
}

// scanEntityText scans ent's body, starting at *posPtr, accumulating the
// expanded size into *expandedSize.
//
// Return value: how the scan ended, see entityScanResult.
//
// *blockerOut (set only for entityScanBlocked): the non-empty entity the scan
// stopped at because its expanded size has not been computed yet. The caller
// computes that size first and calls again with *posPtr unchanged to resume.
//
// *posPtr (in/out, scan cursor): advanced to end-of-text on a complete scan,
// or parked at the offending reference otherwise, so a follow-up call
// resumes from the same position. Not meaningful after entityScanOverflow.
//
// *expandedSize (in/out, expanded-byte accumulator): the expanded size of
// this one ent (its text plus the expandedSize of entities it references),
// not a total across all entities. Not meaningful after entityScanOverflow;
// the overflowing value is never stored anywhere.
func scanEntityText(p *Parser, ent *entity, posPtr *int, expandedSize *uint64, blockerOut **entity) entityScanResult {
	if blockerOut != nil {
		*blockerOut = nil
	}
	refChar := byte('&')
	refTable := p.dtd.generalEntities
	if ent.isParam {
		refChar = '%'
		refTable = p.dtd.paramEntities
	}

	text := ent.textPtr
	pos := *posPtr
	end := ent.textLen

	for pos < end {
		// Detect and skip CDATA/comment/PI sections because entities have no
		// effect in these places.
		if text[pos] == '<' {
			// Detect CDATA/comment/PI section start.
			tok, openTextLen := isCDataCommentOrPIStart(text[pos:end], end-pos)
			if tok != XML_TOK_INVALID {
				// Detect and avoid integer overflow.
				if uint64(openTextLen) > maxBigCount-*expandedSize {
					return entityScanOverflow
				}
				*expandedSize += uint64(openTextLen)
				pos += openTextLen

				// Detect CDATA/comment/PI section end.
				var closeText []byte
				switch tok {
				case XML_TOK_CDATA_SECT_OPEN:
					closeText = cdataClose
				case XML_TOK_COMMENT:
					closeText = commentClose
				case XML_TOK_PI:
					closeText = piClose
				}

				remainderLen := end - pos
				closeStart := xcsnstr(text[pos:end], closeText, remainderLen)
				if closeStart < 0 {
					// The CDATA/comment/PI section is NOT terminated.
					if uint64(remainderLen) > maxBigCount-*expandedSize {
						return entityScanOverflow
					}
					*expandedSize += uint64(remainderLen)
					*posPtr = end
					return entityScanComplete
				}

				// The CDATA/comment/PI section is terminated.
				skippedLen := closeStart + len(closeText)

				// Detect and avoid integer overflow.
				if uint64(skippedLen) > maxBigCount-*expandedSize {
					return entityScanOverflow
				}
				*expandedSize += uint64(skippedLen)
				pos += skippedLen
				continue
			}
		}

		// Detect an entity reference.
		if text[pos] != refChar {
			// Detect and avoid integer overflow.
			if *expandedSize == maxBigCount {
				return entityScanOverflow
			}
			*expandedSize++
			pos++
			continue
		}

		nameStart := pos + 1
		nameEnd := nameStart
		for nameEnd < end && text[nameEnd] != ';' {
			nameEnd++
		}

		if nameEnd >= end {
			// Unterminated reference at end of text: treat the trailing bytes
			// as literal characters.
			addend := uint64(end - pos)
			// Detect and avoid integer overflow.
			if *expandedSize > maxBigCount-addend {
				return entityScanOverflow
			}
			*expandedSize += addend
			*posPtr = end
			return entityScanComplete
		}

		name := text[nameStart:nameEnd]
		nameLen := nameEnd - nameStart

		// At runtime the whole "&name;"/"%name;" token is re-scanned and
		// charged to the indirect accounting, then its expansion is charged
		// separately; so every reference below counts this token length plus
		// its expansion.
		refTokenLen := uint64(1 + nameLen + 1) // sigil, name, semicolon

		refEntity := refTable[xkey(name)]

		var addend uint64
		switch {
		case refEntity == nil:
			// Predefined entities (amp/lt/gt/quot/apos) are general-only,
			// hence the !ent.isParam guard, and expand to a single character.
			if !ent.isParam && isPredefinedEntityName(name) != 0 {
				addend = refTokenLen + 1
			} else {
				// Undefined entity: expands to nothing, so only the token.
				addend = refTokenLen
			}
		case refEntity.beingAnalyzed:
			// Cycle: refEntity is already on the depth-first search stack, so
			// its expandedSize is not final yet; charge just the token. Do not
			// fail the parse here: per XML 1.0r4, "A parsed entity MUST NOT
			// contain a recursive reference to itself, either directly or
			// indirectly", but also "Only parsed entities that are referenced
			// directly or indirectly within the document are required to be
			// well-formed" - so a declared-but-never-expanded cycle must be
			// accepted; if the cycle is actually expanded, the runtime
			// recursive-ref check reports XML_ERROR_RECURSIVE_ENTITY_REF.
			addend = refTokenLen
		case refEntity.textLen > 0 && refEntity.expandedSize == 0:
			// Non-empty entity whose expanded size has not been computed yet;
			// report refEntity as a blocker so the caller can compute its size
			// first.
			*posPtr = pos
			if blockerOut != nil {
				*blockerOut = refEntity
			}
			return entityScanBlocked
		case refEntity.expandedSize > 0:
			// refEntity is fully resolved: expandedSize holds its final
			// expanded size (a non-zero value is never a partial here - the
			// only entity that holds a partial value for a short time is one currently on the
			// resolve stack, which is caught by the beingAnalyzed case above).
			// Add the token plus that expansion.
			if refEntity.expandedSize > maxBigCount-refTokenLen {
				return entityScanOverflow
			}
			addend = refTokenLen + refEntity.expandedSize
		default:
			// Empty entity (textLen == 0): expands to nothing, so only the
			// token.
			addend = refTokenLen
		}

		// Detect and avoid integer overflow.
		if *expandedSize > maxBigCount-addend {
			return entityScanOverflow
		}
		*expandedSize += addend
		pos = nameEnd + 1
	}

	// The loop only exits here with pos == end (a complete scan).
	*posPtr = end
	return entityScanComplete
}

// resolveEntityClosureExpandedSize resolves expandedSize using an iterative
// depth-first search over the reference graph. Each entity is scanned at most
// twice (once on push, once after its blocker resolves), so the total work is
// O(N + T) where N is the number of entities and T is the sum of all
// entities' textLen. beingAnalyzed marks the entities currently on the stack
// for cycle detection; it is cleared again on pop.
// Returns XML_ERROR_NO_MEMORY if the stack cannot be allocated, and
// XML_ERROR_AMPLIFICATION_LIMIT_BREACH if an entity's expanded size
// overflows the 64-bit count.
func resolveEntityClosureExpandedSize(p *Parser, table map[string]*entity, root *entity) XMLError {
	if root == nil || root.expandedSize != 0 || root.textPtr == nil || root.textLen == 0 {
		return XML_ERROR_NONE
	}
	if len(table) == 0 {
		return XML_ERROR_NONE
	}

	// orochi: the C analysis stack is a MALLOC'd array of one pointer per
	// table entry, freed before returning; its allocation is subject to the
	// allocation tracker, so only the tolerance check is kept here.
	if !p.allocIncreaseTolerable(uint64(8 + 8*len(table))) {
		return XML_ERROR_NO_MEMORY
	}
	stack := make([]*entity, 0, len(table))

	rootParser := p.root()

	stack = append(stack, root)
	root.beingAnalyzed = true
	rootParser.entityStats.currentDepth++
	if rootParser.entityStats.currentDepth > rootParser.entityStats.maximumDepthSeen {
		rootParser.entityStats.maximumDepthSeen++
	}

	for len(stack) > 0 {
		e := stack[len(stack)-1]
		sizeSoFar := e.expandedSize
		var blocker *entity

		scanResult := scanEntityText(p, e, &e.scanPtr, &sizeSoFar, &blocker)
		switch scanResult {
		case entityScanComplete, entityScanBlocked:
			// Save the size accumulated so far; together with scanPtr it is
			// the state that lets the scan resume once the blocker's size has
			// been computed. This is the one place where expandedSize, for a short time,
			// holds neither 0 nor the final size - only while the entity is on
			// the stack, where the beingAnalyzed check in scanEntityText keeps
			// every other reader away from the intermediate value.
			e.expandedSize = sizeSoFar
		}

		switch scanResult {
		case entityScanOverflow:
			// Abort parsing right away; the beingAnalyzed marks still set on
			// the stacked entities do not matter once the parse is dead.
			return XML_ERROR_AMPLIFICATION_LIMIT_BREACH

		case entityScanComplete:
			e.beingAnalyzed = false
			stack = stack[:len(stack)-1]
			rootParser.entityStats.currentDepth--

		case entityScanBlocked:
			// Push the blocker. A blocker's expanded size is always still
			// uncomputed and it is never already on the stack, so each entity
			// is pushed at most once and len(stack) <= len(table).
			stack = append(stack, blocker)
			blocker.beingAnalyzed = true
			rootParser.entityStats.currentDepth++
			if rootParser.entityStats.currentDepth > rootParser.entityStats.maximumDepthSeen {
				rootParser.entityStats.maximumDepthSeen++
			}
		}
	}
	return XML_ERROR_NONE
}

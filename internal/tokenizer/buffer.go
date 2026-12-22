// Translates Parser/lexer/buffer.c and Parser/lexer/buffer.h from CPython 3.15.3.
package tokenizer

/*
Traverse and remember all f-string buffers, in order to be able to restore

	them after reallocating tok->buf
*/
func _PyLexer_remember_fstring_buffers(tok *State) {
	for index := tok.TokModeStackIndex; index >= 0; index-- {
		mode := &tok.TokModeStack[index]
		if mode.Start == -1 {
			mode.StartOffset = -1
		} else {
			mode.StartOffset = mode.Start - tok.BufPos
		}
		if mode.MultiLineStart == -1 {
			mode.MultiLineStartOffset = -1
		} else {
			mode.MultiLineStartOffset = mode.MultiLineStart - tok.BufPos
		}
		if mode.LastExprStart == -1 {
			mode.LastExprStartOffset = -1
		} else {
			mode.LastExprStartOffset = mode.LastExprStart - tok.BufPos
		}
	}
}

/* Traverse and restore all f-string buffers after reallocating tok->buf */
func _PyLexer_restore_fstring_buffers(tok *State) {
	for index := tok.TokModeStackIndex; index >= 0; index-- {
		mode := &tok.TokModeStack[index]
		if mode.StartOffset < 0 {
			mode.Start = -1
		} else {
			mode.Start = tok.BufPos + mode.StartOffset
		}
		if mode.MultiLineStartOffset < 0 {
			mode.MultiLineStart = -1
		} else {
			mode.MultiLineStart = tok.BufPos + mode.MultiLineStartOffset
		}
		if mode.LastExprStartOffset < 0 {
			mode.LastExprStart = -1
		} else {
			mode.LastExprStart = tok.BufPos + mode.LastExprStartOffset
		}
	}
}

/* Reserve SIZE additional bytes in TOK's input buffer. */
func _PyLexer_tok_reserve_buf(tok *State, size int) int {
	cur := tok.Cur - tok.BufPos
	oldsize := tok.Inp - tok.BufPos
	grow := size
	if oldsize>>1 > grow {
		grow = oldsize >> 1
	}
	newsize := oldsize + grow
	if newsize > tok.End-tok.BufPos {
		// orochi: offsets into State.Buf do not move when the backing slice
		// grows, so the C rebasing steps are unnecessary. The allocation size
		// and all offset arithmetic remain the same.
		need := tok.BufPos + newsize
		if have := len(tok.Buf); have < need {
			// orochi: with each line that a string or a bracket adds, newsize
			// is above the end that the last call set, and C reallocates,
			// mostly in place. The spare capacity keeps the copies of the
			// buffer few.
			if need > cap(tok.Buf) {
				nbuf := make([]byte, have, 2*need)
				copy(nbuf, tok.Buf)
				tok.Buf = nbuf
			}
			tok.Buf = tok.Buf[:need]
			clear(tok.Buf[have:])
		}
		tok.Cur = tok.BufPos + cur
		tok.Inp = tok.BufPos + oldsize
		tok.End = tok.BufPos + newsize
	}
	return 1
}

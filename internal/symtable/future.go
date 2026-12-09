// Translated from CPython 3.14.6 Python/future.c: future-statement parsing.
// The CO_FUTURE_* values are from Include/cpython/code.h and the feature names
// and PyCF_ALLOW_TOP_LEVEL_AWAIT from Include/cpython/compile.h.

package symtable

import (
	"github.com/i2y/orochi/internal/ast"
	"github.com/i2y/orochi/internal/pyerr"
)

const UNDEFINED_FUTURE_FEATURE = "future feature %.100s is not defined"

// CO_FUTURE_* flags (Include/cpython/code.h).
const (
	CO_FUTURE_DIVISION         = 0x20000
	CO_FUTURE_ABSOLUTE_IMPORT  = 0x40000 /* do absolute imports by default */
	CO_FUTURE_WITH_STATEMENT   = 0x80000
	CO_FUTURE_PRINT_FUNCTION   = 0x100000
	CO_FUTURE_UNICODE_LITERALS = 0x200000
	CO_FUTURE_BARRY_AS_BDFL    = 0x400000
	CO_FUTURE_GENERATOR_STOP   = 0x800000
	CO_FUTURE_ANNOTATIONS      = 0x1000000
)

// PyCF_ALLOW_TOP_LEVEL_AWAIT (Include/cpython/compile.h).
const PyCF_ALLOW_TOP_LEVEL_AWAIT = 0x2000

const PyCF_MASK = CO_FUTURE_DIVISION | CO_FUTURE_ABSOLUTE_IMPORT |
	CO_FUTURE_WITH_STATEMENT | CO_FUTURE_PRINT_FUNCTION |
	CO_FUTURE_UNICODE_LITERALS | CO_FUTURE_BARRY_AS_BDFL |
	CO_FUTURE_GENERATOR_STOP | CO_FUTURE_ANNOTATIONS

// Future feature names (Include/cpython/compile.h).
const (
	FUTURE_NESTED_SCOPES    = "nested_scopes"
	FUTURE_GENERATORS       = "generators"
	FUTURE_DIVISION         = "division"
	FUTURE_ABSOLUTE_IMPORT  = "absolute_import"
	FUTURE_WITH_STATEMENT   = "with_statement"
	FUTURE_PRINT_FUNCTION   = "print_function"
	FUTURE_UNICODE_LITERALS = "unicode_literals"
	FUTURE_BARRY_AS_BDFL    = "barry_as_FLUFL"
	FUTURE_GENERATOR_STOP   = "generator_stop"
	FUTURE_ANNOTATIONS      = "annotations"
)

// _PyAST_GetDocString translates Python/ast.c's function of the same name;
// future.c and symtable.c both use it.
func _PyAST_GetDocString(body []ast.StmtTy) bool {
	if len(body) == 0 {
		return false
	}
	st, ok := body[0].(*ast.Expr)
	if !ok {
		return false
	}
	e, ok := st.Value.(*ast.Constant)
	if !ok {
		return false
	}
	_, ok = e.Value.(ast.Str)
	return ok
}

func syntaxErrorAt(msg, filename string, loc PySourceLocation, src []byte) *pyerr.Exception {
	// orochi: CPython's symtable.c passes AST byte columns straight to
	// PyErr_RangedSyntaxLocationObject (adding one); unlike the parser, it
	// does not convert them to character columns. This helper preserves that
	// observed CPython behavior so differential tests match. src is used only
	// for Text when available.
	e := &pyerr.Exception{
		Type:         "SyntaxError",
		Msg:          msg,
		Located:      true,
		AttrsOnly:    true,
		Filename:     filename,
		Lineno:       loc.Lineno,
		Offset:       loc.ColOffset + 1,
		EndLineno:    loc.EndLineno,
		EndOffset:    loc.EndColOffset + 1,
		EndLinenoSet: loc.EndLineno >= 0,
		EndOffsetSet: loc.EndColOffset >= 0,
	}
	if src != nil && loc.Lineno > 0 {
		if line, ok := sourceLine(src, loc.Lineno); ok {
			e.Text = &line
		}
	}
	return e
}

func sourceLine(src []byte, lineno int) (string, bool) {
	if lineno <= 0 {
		return "", false
	}
	start := 0
	line := 1
	for i, c := range src {
		if line == lineno {
			end := len(src)
			for j := start; j < len(src); j++ {
				if src[j] == '\n' {
					end = j + 1
					break
				}
			}
			return string(src[start:end]), true
		}
		if c == '\n' {
			line++
			start = i + 1
		}
	}
	if line == lineno && start <= len(src) {
		return string(src[start:]), true
	}
	return "", false
}

func truncate100Bytes(s string) string {
	if len(s) <= 100 {
		return s
	}
	// CPython's %.100s truncates the UTF-8 byte string at 100 bytes, even if
	// that cuts a multibyte sequence.
	return s[:100]
}

func future_check_features(ff *PyFutureFeatures, s *ast.ImportFrom, filename string, src []byte) *pyerr.Exception {
	for _, name := range s.Names {
		feature := name.Name
		switch feature {
		case FUTURE_NESTED_SCOPES,
			FUTURE_GENERATORS,
			FUTURE_DIVISION,
			FUTURE_ABSOLUTE_IMPORT,
			FUTURE_WITH_STATEMENT,
			FUTURE_PRINT_FUNCTION,
			FUTURE_UNICODE_LITERALS,
			FUTURE_GENERATOR_STOP:
			continue
		case FUTURE_BARRY_AS_BDFL:
			ff.FfFeatures |= CO_FUTURE_BARRY_AS_BDFL
		case FUTURE_ANNOTATIONS:
			ff.FfFeatures |= CO_FUTURE_ANNOTATIONS
		case "braces":
			return syntaxErrorAt("not a chance", filename, SRC_LOCATION_FROM_AST(name), src)
		default:
			return syntaxErrorAt("future feature "+truncate100Bytes(feature)+" is not defined", filename,
				SRC_LOCATION_FROM_AST(name), src)
		}
	}
	return nil
}

func future_parse(ff *PyFutureFeatures, mod ast.ModTy, filename string, src []byte) *pyerr.Exception {
	var body []ast.StmtTy
	switch m := mod.(type) {
	case *ast.Module:
		body = m.Body
	case *ast.Interactive:
		body = m.Body
	default:
		return nil
	}
	if len(body) == 0 {
		return nil
	}
	i := 0
	if _PyAST_GetDocString(body) {
		i++
	}
	for ; i < len(body); i++ {
		s := body[i]
		imp, ok := s.(*ast.ImportFrom)
		if !ok || imp.Level != 0 {
			return nil
		}
		if imp.Module == "__future__" {
			if err := future_check_features(ff, imp, filename, src); err != nil {
				return err
			}
			ff.FfLocation = SRC_LOCATION_FROM_AST(imp)
		} else {
			return nil
		}
	}
	return nil
}

// _PyFuture_FromAST translates CPython's function of the same name. The
// optional src argument supplies the source text for SyntaxError.text.
//
// orochi: because identifiers beginning with '_' are not exported by Go,
// PyFutureFromAST is the exported spelling used by other packages.
func _PyFuture_FromAST(mod ast.ModTy, filename string, src ...[]byte) (*PyFutureFeatures, *pyerr.Exception) {
	ff := &PyFutureFeatures{
		FfFeatures: 0,
		FfLocation: PySourceLocation{-1, -1, -1, -1},
	}
	var source []byte
	if len(src) != 0 {
		source = src[0]
	}
	if err := future_parse(ff, mod, filename, source); err != nil {
		return ff, err
	}
	return ff, nil
}

// PyFutureFromAST is the exported spelling of _PyFuture_FromAST.
func PyFutureFromAST(mod ast.ModTy, filename string, src ...[]byte) (*PyFutureFeatures, *pyerr.Exception) {
	return _PyFuture_FromAST(mod, filename, src...)
}

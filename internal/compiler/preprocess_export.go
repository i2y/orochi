// Translates _PyCompile_AstPreprocess of Python/compile.c of CPython 3.14.6,
// which the VM runs for compile() with PyCF_ONLY_AST and for the trees that
// compile() is given (internal/vm's _PyCompile_AstPreprocess, python_ast.go).

package compiler

import (
	"github.com/i2y/orochi/internal/ast"
	"github.com/i2y/orochi/internal/pyerr"
	"github.com/i2y/orochi/internal/symtable"
)

// PyCompileAstPreprocess is _PyCompile_AstPreprocess: it reads the future
// features of mod, the tree of the file filename, and preprocesses mod
// with them and cfFlags (the compiler flags) at the optimization level
// optimize. noConstFolding (C's no_const_folding, _PyAST_Preprocess's
// syntax_check_only) asks for an unoptimized tree. It returns nil, or the
// SyntaxError.
//
// orochi: exported under this name, as Go does not export names that
// start with an underscore. The arena disappears. C resolves optimize -1
// from the configuration (_Py_GetConfig()->optimization_level), which this
// package does not have: the VM resolves it before the call, and -1 is 0
// here, as in Compile. _PyAST_Preprocess gets enable_warnings 0, so
// preprocess gets no warn function (and no source); and preprocess folds
// no constants (codegen folds them, see preprocess.go), so noConstFolding
// changes nothing.
func PyCompileAstPreprocess(mod ast.ModTy, filename string, cfFlags int, optimize int, noConstFolding bool) *pyerr.Exception {
	future, ex := symtable.PyFutureFromAST(mod, filename)
	if ex != nil {
		return ex
	}
	flags := future.FfFeatures | cfFlags
	if optimize == -1 {
		optimize = 0
	}
	if ex := preprocess(mod, filename, optimize, flags, nil, nil); ex != nil {
		return ex
	}
	return nil
}

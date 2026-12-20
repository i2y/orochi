// Translated from CPython 3.14.6 Python/codegen.c: import statements and the
// simple statement part of annotation handling. PEP 649 deferred annotation
// functions are incomplete; see .cache/report.md when produced.

package compiler

import (
	"strings"

	"github.com/i2y/orochi/internal/ast"
	"github.com/i2y/orochi/internal/bytecode"
	"github.com/i2y/orochi/internal/pyerr"
)

func identifierLastPart(s string) string {
	if i := strings.LastIndexByte(s, '.'); i >= 0 {
		return s[i+1:]
	}
	return s
}
func identifierFirstPart(s string) string {
	if i := strings.IndexByte(s, '.'); i >= 0 {
		return s[:i]
	}
	return s
}

// inExceptionHandler is _PyCompile_InExceptionHandler: whether any open
// compiler block belongs to a try statement or an exception handler.
func (c *compiler) inExceptionHandler() bool {
	for _, block := range c.u.fblocks {
		switch block.typ {
		case fblockTryExcept, fblockFinallyTry, fblockFinallyEnd,
			fblockExceptionHandler, fblockExceptionGroupHandler, fblockHandlerCleanup:
			return true
		}
	}
	return false
}

// validateLazyImport is codegen_validate_lazy_import. The symtable rejects
// the function, class and try/except contexts first; this is the compiler's
// module-scope check of CPython 3.15.
func (c *compiler) validateLazyImport(loc location) *pyerr.Exception {
	if c.u.scopeType != COMPILE_SCOPE_MODULE {
		return c.error(loc, "lazy imports only allowed in module scope")
	}
	return nil
}

// importNameFlags is the low-bit lazy state of CPython 3.15's IMPORT_NAME:
// 0 is the default, 1 an explicit lazy import and 2 a forced eager import.
func (c *compiler) importNameFlags(isLazy bool, starImport bool, loc location) (uint8, *pyerr.Exception) {
	if isLazy {
		if starImport {
			return 0, c.error(loc, "cannot lazy import *")
		}
		if ex := c.validateLazyImport(loc); ex != nil {
			return 0, ex
		}
		return 1, nil
	}
	if c.inExceptionHandler() || c.u.scopeType != COMPILE_SCOPE_MODULE || starImport {
		return 2, nil
	}
	return 0, nil
}

func (c *compiler) codegenImport(x *ast.Import) *pyerr.Exception {
	loc := LOC(x)
	for _, a := range x.Names {
		levelrun := c.u.regs.allocRun(2)
		c.u.seq.emit(loc, bytecode.OpLoadInt, 0, levelrun, 0, 0)
		c.emitLoadNone(loc, levelrun+1)
		ni := c.addopName(string(a.Name))
		flags, ex := c.importNameFlags(x.IsLazy != 0, false, loc)
		if ex != nil {
			return ex
		}
		res := c.u.regs.alloc()
		c.u.seq.emit(loc, bytecode.OpImportName, flags, res, ni, levelrun)
		if a.Asname != "" {
			// A dotted as-import imports the tail attributes one at a time
			// (codegen_import_as: ADDOP_N, so they are not mangled).
			cur := res
			parts := strings.Split(string(a.Name), ".")
			for _, p := range parts[1:] {
				out := c.u.regs.alloc()
				c.u.seq.emit(loc, bytecode.OpImportFrom, 0, out, cur, int32(c.addName(p)))
				cur = out
			}
			c.storeName(loc, string(a.Asname), cur)
		} else {
			c.storeName(loc, identifierFirstPart(string(a.Name)), res)
		}
	}
	return nil
}

// codegenImportFrom is codegen_from_import. IMPORT_NAME reads the level
// and the fromlist from two consecutive registers (C and C+1).
func (c *compiler) codegenImportFrom(x *ast.ImportFrom) *pyerr.Exception {
	loc := LOC(x)
	n := len(x.Names)

	run := c.u.regs.allocRun(2)
	c.u.seq.emit(loc, bytecode.OpLoadInt, 0, run, int32(x.Level), 0)

	/* build up the names */
	names := make([]string, n)
	for i, a := range x.Names {
		names[i] = string(a.Name)
	}

	idx := c.addConst(tupleConstStrings(names))
	c.u.seq.emit(loc, bytecode.OpLoadConst, 0, run+1, int32(idx), 0)

	starImport := len(x.Names) != 0 && strings.HasPrefix(string(x.Names[0].Name), "*")
	flags, ex := c.importNameFlags(x.IsLazy != 0, starImport, loc)
	if ex != nil {
		return ex
	}
	res := c.u.regs.alloc()
	if x.Module != "" {
		c.u.seq.emit(loc, bytecode.OpImportName, flags, res, c.addopName(string(x.Module)), run)
	} else {
		c.u.seq.emit(loc, bytecode.OpImportName, flags, res, c.addopName(""), run)
	}
	for i, alias := range x.Names {
		if i == 0 && starImport {
			c.u.seq.emit(loc, bytecode.OpIntrinsic1, 0, res, res, INTRINSIC_IMPORT_STAR)
			return nil
		}

		v := c.u.regs.alloc()
		c.u.seq.emit(loc, bytecode.OpImportFrom, 0, v, res, c.addopName(string(alias.Name)))
		storeName := string(alias.Name)
		if alias.Asname != "" {
			storeName = string(alias.Asname)
		}

		c.storeName(loc, storeName, v)
	}
	return nil
}

func (c *compiler) codegenAnnotationStatement(x *ast.AnnAssign) *pyerr.Exception {
	// With no future/PEP649 implementation yet, annotations still need evaluation
	// for non-simple module and class annotations. Simple module annotations are
	// entered into __annotations__ by the VM's SETUP_ANNOTATIONS machinery.
	if x.Value != nil {
		return nil
	}
	return nil
}

func (c *compiler) codegenTypeAlias(x *ast.TypeAlias) *pyerr.Exception {
	loc := LOC(x)
	nameExpr, ok := x.Name.(*ast.Name)
	if !ok {
		return c.error(loc, "type alias name is not a Name")
	}
	name := string(nameExpr.Id)
	isGeneric := len(x.TypeParams) != 0
	if isGeneric {
		if !c.enterTypeParametersScope(x, name, loc.Lineno, "", 0) {
			return c.err
		}
	}

	// In a generic alias the name is evaluated before the type parameters;
	// otherwise the second item is None.
	nameReg := c.u.regs.alloc()
	ni := c.addConst(bytecode.Const{Kind: bytecode.ConstStr, Str: name})
	c.u.seq.emit(loc, bytecode.OpLoadConst, 0, nameReg, int32(ni), 0)
	typeParams := c.u.regs.alloc()
	if isGeneric {
		tp, ex := c.codegenTypeParams(x.TypeParams)
		if ex != nil {
			return ex
		}
		c.u.seq.emit(loc, bytecode.OpMove, 0, typeParams, tp, 0)
	} else {
		c.emitLoadNone(loc, typeParams)
	}

	// codegen_typealias_body: the value is in a lazy annotation scope whose
	// function has the defaults tuple (1,).
	defaults := oneTupleReg(c, loc)
	if !c.enterScope(name, COMPILE_SCOPE_ANNOTATIONS, x, loc.Lineno, "", 0, 1, 0) {
		return c.err
	}
	format := int32(0)
	limit := c.u.regs.alloc()
	c.u.seq.emit(loc, bytecode.OpLoadInt, 0, limit, 2, 0)
	cmp := c.u.regs.alloc()
	c.u.seq.emit(loc, bytecode.OpGt, 0, cmp, format, limit)
	body := c.u.seq.newLabel()
	c.u.seq.emitJump(loc, bytecode.OpJumpIfFalse, body, cmp, 0)
	err := c.u.regs.alloc()
	c.u.seq.emit(loc, bytecode.OpLoadCommonConstant, 0, err, 1, 0)
	c.u.seq.emit(loc, bytecode.OpRaise, 0, err, -1, 0)
	c.u.seq.useLabel(body)
	value := c.u.regs.alloc()
	if ex := c.visitExpr(x.Value, value); ex != nil {
		c.exitScope()
		return ex
	}
	c.u.seq.emit(loc, bytecode.OpReturn, 0, value, 0, 0)
	co, ex := c.optimizeAndAssemble(false)
	c.exitScope()
	if ex != nil {
		return ex
	}
	lazy := c.u.regs.alloc()
	if ex := c.emitMakeFunction(loc, co, MAKE_FUNCTION_DEFAULTS, lazy, defaults, -1, -1, -1); ex != nil {
		return ex
	}

	run := c.u.regs.allocRun(3)
	c.u.seq.emit(loc, bytecode.OpMove, 0, run, nameReg, 0)
	c.u.seq.emit(loc, bytecode.OpMove, 0, run+1, typeParams, 0)
	c.u.seq.emit(loc, bytecode.OpMove, 0, run+2, lazy, 0)
	tuple := c.u.regs.alloc()
	c.u.seq.emit(loc, bytecode.OpBuildTuple, 0, tuple, run, 3)
	alias := c.u.regs.alloc()
	c.u.seq.emit(loc, bytecode.OpIntrinsic1, 0, alias, tuple, INTRINSIC_TYPEALIAS)
	if isGeneric {
		out, ex := c.finishTypeParametersScope(loc, alias)
		if ex != nil {
			return ex
		}
		alias = out
	}
	c.storeName(loc, name, alias)
	return nil
}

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

func (c *compiler) codegenImport(x *ast.Import) *pyerr.Exception {
	loc := LOC(x)
	for _, a := range x.Names {
		levelrun := c.u.regs.allocRun(2)
		c.u.seq.emit(loc, bytecode.OpLoadInt, 0, levelrun, 0, 0)
		c.emitLoadNone(loc, levelrun+1)
		ni := c.addName(string(a.Name))
		res := c.u.regs.alloc()
		c.u.seq.emit(loc, bytecode.OpImportName, 0, res, int32(ni), levelrun)
		if a.Asname != "" {
			// A dotted as-import imports the tail attributes one at a time.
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

	res := c.u.regs.alloc()
	if x.Module != "" {
		c.u.seq.emit(loc, bytecode.OpImportName, 0, res, int32(c.addName(string(x.Module))), run)
	} else {
		c.u.seq.emit(loc, bytecode.OpImportName, 0, res, int32(c.addName("")), run)
	}
	for i, alias := range x.Names {
		if i == 0 && strings.HasPrefix(string(alias.Name), "*") {
			c.u.seq.emit(loc, bytecode.OpIntrinsic1, 0, res, res, INTRINSIC_IMPORT_STAR)
			return nil
		}

		v := c.u.regs.alloc()
		c.u.seq.emit(loc, bytecode.OpImportFrom, 0, v, res, int32(c.addName(string(alias.Name))))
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
	// orochi: the annotation scope and lazy evaluation of PEP 695 aliases are
	// not complete. Compile the value eagerly so ordinary aliases execute.
	v := c.u.regs.alloc()
	if ex := c.visitExpr(x.Value, v); ex != nil {
		return ex
	}
	n := c.u.regs.alloc()
	if ex := c.visitExpr(x.Name, n); ex != nil {
		return ex
	}
	c.u.seq.emit(LOC(x), bytecode.OpIntrinsic2, 0, v, n, INTRINSIC_TYPEALIAS)
	if nm, ok := x.Name.(*ast.Name); ok {
		c.storeName(LOC(x), string(nm.Id), v)
	}
	return nil
}

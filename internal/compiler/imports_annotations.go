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

func (c *compiler) codegenImportFrom(x *ast.ImportFrom) *pyerr.Exception {
	loc := LOC(x)
	if len(x.Names) == 1 && string(x.Names[0].Name) == "*" {
		if c.u.scopeType != COMPILE_SCOPE_MODULE {
			return c.error(loc, "import * only allowed at module level")
		}
		mod := c.u.regs.alloc()
		c.emitLoadNone(loc, mod)
		res := c.u.regs.alloc()
		name := ""
		if x.Module != "" {
			name = string(x.Module)
		}
		c.u.seq.emit(loc, bytecode.OpImportName, byte(x.Level), res, int32(c.addName(name)), mod)
		c.u.seq.emit(loc, bytecode.OpIntrinsic1, 0, res, res, INTRINSIC_IMPORT_STAR)
		return nil
	}
	names := make([]string, len(x.Names))
	for i, a := range x.Names {
		names[i] = string(a.Name)
	}
	from := c.u.regs.alloc()
	idx := c.addConst(tupleConstStrings(names))
	c.u.seq.emit(loc, bytecode.OpLoadConst, 0, from, int32(idx), 0)
	name := ""
	if x.Module != "" {
		name = string(x.Module)
	}
	res := c.u.regs.alloc()
	c.u.seq.emit(loc, bytecode.OpImportName, byte(x.Level), res, int32(c.addName(name)), from)
	for _, a := range x.Names {
		v := c.u.regs.alloc()
		c.u.seq.emit(loc, bytecode.OpImportFrom, 0, v, res, int32(c.addName(string(a.Name))))
		bind := string(a.Asname)
		if bind == "" {
			bind = string(a.Name)
		}
		c.storeName(loc, bind, v)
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

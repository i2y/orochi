// Package pyimports finds the import statements of a Python source, without
// running it: it reads the operands of the compiler's import instructions.
package pyimports

import (
	"bytes"
	"fmt"
	"slices"
	"strings"

	"github.com/i2y/orochi/internal/ast"
	"github.com/i2y/orochi/internal/bytecode"
	"github.com/i2y/orochi/internal/compiler"
	"github.com/i2y/orochi/internal/parser"
	"github.com/i2y/orochi/internal/pyerr"
	"github.com/i2y/orochi/internal/tokenizer"
)

// Use is one ImportName instruction whose operands are known. Name is
// the dotted name in the code object, before relative-import resolution;
// Level is the number of leading dots; Fromlist is nil for a plain import.
type Use struct {
	Name     string
	Level    int
	Fromlist []string
	Line     int
	Constant bool
}

// Imports reports whether the source of the file filename has an import
// statement of the module name (a.b) or of a module in it, in any of its
// forms: import a.b, from a.b import c, from a import b. It says yes for a
// source that it cannot compile, such as one in an encoding that needs a
// codec.
func Imports(filename string, src []byte, name string) bool {
	_, code, err := Compile(filename, src, nil)
	if err != nil {
		return true
	}
	parent, last := "", name
	if i := strings.LastIndexByte(name, '.'); i >= 0 {
		parent, last = name[:i], name[i+1:]
	}
	for _, u := range Uses(code, true) {
		if u.Level != 0 {
			continue
		}
		if u.Name == name || strings.HasPrefix(u.Name, name+".") || parent != "" && u.Name == parent && slices.Contains(u.Fromlist, last) {
			return true
		}
	}
	return false
}

// Uses returns the import statements that code has after the compiler's
// dead-code elimination, and with nested those of the code in it too.
func Uses(code *bytecode.Code, nested bool) []Use {
	var out []Use
	var scan func(*bytecode.Code)
	scan = func(co *bytecode.Code) {
		for pc, ins := range co.Instrs {
			if ins.Op != bytecode.OpImportName {
				continue
			}
			u := Use{Line: int(co.Positions[pc].Line), Constant: true}
			u.Name, u.Level, u.Fromlist, u.Constant = importOperands(co, pc)
			out = append(out, u)
		}
		if nested {
			for _, c := range co.Consts {
				if c.Kind == bytecode.ConstCode {
					scan(c.Code)
				}
			}
		}
	}
	scan(code)
	return out
}

// importOperands decodes an ImportName. The compiler places the level in
// register C and the fromlist in register C+1, immediately before the
// instruction (internal/compiler/imports_annotations.go).
func importOperands(co *bytecode.Code, pc int) (name string, level int, fromlist []string, constant bool) {
	ins := co.Instrs[pc]
	if int(ins.B) >= len(co.Names) {
		return "", 0, nil, false
	}
	name = co.Names[ins.B]
	if pc < 2 {
		return name, 0, nil, false
	}
	levelIns, listIns := co.Instrs[pc-2], co.Instrs[pc-1]
	if levelIns.A != ins.C || listIns.A != ins.C+1 {
		return name, 0, nil, false
	}
	switch levelIns.Op {
	case bytecode.OpLoadInt:
		level = int(levelIns.B)
	case bytecode.OpLoadConst:
		c := co.Consts[levelIns.B]
		if c.Kind != bytecode.ConstInt || c.Big != nil {
			return name, 0, nil, false
		}
		level = int(c.Int)
	default:
		return name, 0, nil, false
	}
	if listIns.Op == bytecode.OpLoadNone {
		return name, level, nil, true
	}
	if listIns.Op != bytecode.OpLoadConst {
		return name, level, nil, false
	}
	c := co.Consts[listIns.B]
	if c.Kind == bytecode.ConstNone {
		return name, level, nil, true
	}
	if c.Kind != bytecode.ConstTuple {
		return name, level, nil, false
	}
	fromlist = make([]string, len(c.Items))
	for i, item := range c.Items {
		if item.Kind != bytecode.ConstStr {
			return name, level, nil, false
		}
		fromlist[i] = item.Str
	}
	return name, level, fromlist, true
}

// Compile parses and compiles the source of a module. codecs decodes a source in
// an encoding of its own, and may be nil.
func Compile(filename string, src []byte, codecs tokenizer.Codecs) (*ast.Module, *bytecode.Code, error) {
	if bytes.IndexByte(src, 0) >= 0 {
		// compile() and importlib refuse such a source; the parser reads up
		// to the first null byte.
		return nil, nil, pyerr.New("SyntaxError", "source code string cannot contain null bytes")
	}
	flags := parser.PyCF_SOURCE_IS_UTF8
	mod, exc := parser.ParseString(src, filename, parser.Py_file_input,
		&parser.PyCompilerFlags{CfFlags: flags, CfFeatureVersion: parser.PY_MINOR_VERSION},
		&parser.ParserOptions{Codecs: codecs})
	if exc != nil {
		return nil, nil, exc
	}
	code, exc := compiler.Compile(mod, filename, "exec", &flags, 0, nil, nil)
	if exc != nil {
		return nil, nil, exc
	}
	m, ok := mod.(*ast.Module)
	if !ok {
		return nil, nil, fmt.Errorf("%s: the parser returned %T, not a module", filename, mod)
	}
	return m, code, nil
}

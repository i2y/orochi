package aot

// Import discovery and binding helpers. Nothing in this file runs the
// program: it reads the compiler's import operands and the import statements
// of the module-level abstract syntax tree.

import (
	"slices"
	"strconv"
	"strings"

	"github.com/i2y/orochi/internal/ast"
	"github.com/i2y/orochi/internal/bytecode"
)

// importUse is one ImportName instruction whose operands are known. Name is
// the dotted name in the code object, before relative-import resolution;
// Level is the number of leading dots; Fromlist is nil for a plain import.
type importUse struct {
	Name     string
	Level    int
	Fromlist []string
	Line     int
	Constant bool
}

// ImportsModule reports whether the source of the file filename has an import
// statement of the module name (a.b) or of a module in it, in any of its
// forms: import a.b, from a.b import c, from a import b. It says yes for a
// source that it cannot compile, such as one in an encoding that needs a
// codec.
func ImportsModule(filename string, src []byte, name string) bool {
	_, code, err := compileModuleSource(filename, src, nil)
	if err != nil {
		return true
	}
	parent, last := "", name
	if i := strings.LastIndexByte(name, '.'); i >= 0 {
		parent, last = name[:i], name[i+1:]
	}
	for _, u := range scanImportUses(code, true) {
		if u.Level != 0 {
			continue
		}
		if u.Name == name || strings.HasPrefix(u.Name, name+".") || parent != "" && u.Name == parent && slices.Contains(u.Fromlist, last) {
			return true
		}
	}
	return false
}

func scanImportUses(code *bytecode.Code, nested bool) []importUse {
	var out []importUse
	var scan func(*bytecode.Code)
	scan = func(co *bytecode.Code) {
		for pc, ins := range co.Instrs {
			if ins.Op != bytecode.OpImportName {
				continue
			}
			u := importUse{Line: int(co.Positions[pc].Line), Constant: true}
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

// resolveAbsoluteName applies importlib._bootstrap._resolve_name: bits =
// package.rsplit('.', level - 1), base = '.'.join(bits[:len(bits)-level+1]).
// The caller passes the importing module's computed __package__. A false
// result is either "no known parent package" (an empty package) or "beyond
// top-level package"; the caller knows which one its module is.
func resolveAbsoluteName(name, packageName string, level int) (string, bool) {
	if level == 0 {
		return name, true
	}
	if packageName == "" {
		return "", false
	}
	bits := strings.Split(packageName, ".")
	if len(bits) < level {
		return "", false
	}
	base := strings.Join(bits[:len(bits)-level+1], ".")
	if name == "" {
		return base, true
	}
	return base + "." + name, true
}

func packageOfModule(name string, isPackage bool) string {
	if isPackage {
		return name
	}
	if i := strings.LastIndexByte(name, '.'); i >= 0 {
		return name[:i]
	}
	return ""
}

// importBindingKind is the object that an import statement binds to a
// module-level name.
type importBindingKind uint8

const (
	// bindModule binds a module object: import M, import P.Q or
	// import P.Q as G.
	bindModule importBindingKind = iota + 1
	// bindAttr binds an attribute of the base module: from P import x.
	bindAttr
)

type importBinding struct {
	local  string
	kind   importBindingKind
	module string
	attr   string
	line   int
}

// scanImportBindings finds the live import bindings of the module-level
// statements. "Live" means that the instruction exists after the compiler's
// dead-code elimination: an import after return at module level is not a
// binding, because the module never executes it when it completes normally.
// The scan does not descend into function or class bodies: their imports do
// not bind module globals.
func scanImportBindings(m *ast.Module, code *bytecode.Code, packageName string) map[string][]*importBinding {
	uses := make(map[string]bool)
	for _, u := range scanImportUses(code, false) {
		if u.Constant {
			uses[importUseKey(u.Line, u.Name, u.Level, u.Fromlist)] = true
		}
	}
	bindings := make(map[string][]*importBinding)
	add := func(b *importBinding) {
		bindings[b.local] = append(bindings[b.local], b)
	}
	var walk func(stmts []ast.StmtTy)
	walk = func(stmts []ast.StmtTy) {
		for _, s := range stmts {
			switch x := s.(type) {
			case *ast.Import:
				for _, a := range x.Names {
					raw := string(a.Name)
					if !uses[importUseKey(x.Lineno, raw, 0, nil)] {
						continue
					}
					local := identifierFirstPart(raw)
					module := local
					if a.Asname != "" {
						local = string(a.Asname)
						module = raw
					}
					add(&importBinding{local: local, kind: bindModule, module: module, line: x.Lineno})
				}
			case *ast.ImportFrom:
				raw := string(x.Module)
				names := make([]string, len(x.Names))
				for i, a := range x.Names {
					names[i] = string(a.Name)
				}
				if !uses[importUseKey(x.Lineno, raw, x.Level, names)] {
					continue
				}
				base, ok := resolveAbsoluteName(raw, packageName, x.Level)
				if !ok {
					continue
				}
				for _, a := range x.Names {
					attr := string(a.Name)
					if attr == "*" {
						continue
					}
					local := attr
					if a.Asname != "" {
						local = string(a.Asname)
					}
					add(&importBinding{local: local, kind: bindAttr, module: base, attr: attr, line: x.Lineno})
				}
			case *ast.FunctionDef, *ast.AsyncFunctionDef, *ast.ClassDef:
				// Imports in these bodies do not bind globals of the module.
			case *ast.If:
				walk(x.Body)
				walk(x.Orelse)
			case *ast.While:
				walk(x.Body)
				walk(x.Orelse)
			case *ast.For:
				walk(x.Body)
				walk(x.Orelse)
			case *ast.AsyncFor:
				walk(x.Body)
				walk(x.Orelse)
			case *ast.With:
				walk(x.Body)
			case *ast.AsyncWith:
				walk(x.Body)
			case *ast.Try:
				walk(x.Body)
				for _, h := range x.Handlers {
					if eh, ok := h.(*ast.ExceptHandler); ok {
						walk(eh.Body)
					}
				}
				walk(x.Orelse)
				walk(x.Finalbody)
			case *ast.TryStar:
				walk(x.Body)
				for _, h := range x.Handlers {
					if eh, ok := h.(*ast.ExceptHandler); ok {
						walk(eh.Body)
					}
				}
				walk(x.Orelse)
				walk(x.Finalbody)
			case *ast.Match:
				for _, c := range x.Cases {
					if c != nil {
						walk(c.Body)
					}
				}
			}
		}
	}
	walk(m.Body)
	return bindings
}

func importUseKey(line int, name string, level int, fromlist []string) string {
	var b strings.Builder
	b.WriteString(strconv.Itoa(line))
	b.WriteByte(0)
	b.WriteString(strconv.Itoa(level))
	b.WriteByte(0)
	b.WriteString(name)
	if fromlist != nil {
		for _, item := range fromlist {
			b.WriteByte(0)
			b.WriteString(item)
		}
	} else {
		b.WriteString("\x00plain")
	}
	return b.String()
}

func identifierFirstPart(s string) string {
	if i := strings.IndexByte(s, '.'); i >= 0 {
		return s[:i]
	}
	return s
}

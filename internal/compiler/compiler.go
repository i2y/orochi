// Translated from CPython 3.14.6 Python/compile.c: the compiler state, scope
// metadata, constants, names, qualnames and final code-object assembly.
//
// orochi: reference counting, arenas and CPython's bytes-level assembly are
// absent. The instruction visitors still run in codegen.c's order so that
// co_names, co_consts, variable order and source positions are CPython's.

package compiler

import (
	"fmt"
	"math"
	"math/big"
	"slices"
	"sort"
	"strings"

	"github.com/i2y/orochi/internal/ast"
	"github.com/i2y/orochi/internal/bytecode"
	"github.com/i2y/orochi/internal/pyerr"
	"github.com/i2y/orochi/internal/symtable"
)

const (
	CO_OPTIMIZED                 = 0x0001
	CO_NEWLOCALS                 = 0x0002
	CO_VARARGS                   = 0x0004
	CO_VARKEYWORDS               = 0x0008
	CO_NESTED                    = 0x0010
	CO_GENERATOR                 = 0x0020
	CO_COROUTINE                 = 0x0080
	CO_ASYNC_GENERATOR           = 0x0200
	CO_HAS_DOCSTRING             = 0x4000000
	CO_METHOD                    = 0x8000000
	CO_FAST_ARG_POS              = 0x02
	CO_FAST_ARG_KW               = 0x04
	CO_FAST_ARG_VAR              = 0x08
	CO_FAST_HIDDEN               = 0x10
	CO_FAST_LOCAL                = 0x20
	CO_FAST_CELL                 = 0x40
	CO_FAST_FREE                 = 0x80
	COMPILE_SCOPE_MODULE         = 0
	COMPILE_SCOPE_CLASS          = 1
	COMPILE_SCOPE_FUNCTION       = 2
	COMPILE_SCOPE_ASYNC_FUNCTION = 3
	COMPILE_SCOPE_LAMBDA         = 4
	COMPILE_SCOPE_COMPREHENSION  = 5
	COMPILE_SCOPE_ANNOTATIONS    = 6
	MAKE_FUNCTION_DEFAULTS       = 0x01
	MAKE_FUNCTION_KWDEFAULTS     = 0x02
	MAKE_FUNCTION_ANNOTATIONS    = 0x04
	MAKE_FUNCTION_CLOSURE        = 0x08
	MAKE_FUNCTION_ANNOTATE       = 0x10
)

const (
	INTRINSIC_PRINT                    = 1
	INTRINSIC_IMPORT_STAR              = 2
	INTRINSIC_STOPITERATION_ERROR      = 3
	INTRINSIC_ASYNC_GEN_WRAP           = 4
	INTRINSIC_UNARY_POSITIVE           = 5
	INTRINSIC_LIST_TO_TUPLE            = 6
	INTRINSIC_TYPEVAR                  = 7
	INTRINSIC_PARAMSPEC                = 8
	INTRINSIC_TYPEVARTUPLE             = 9
	INTRINSIC_SUBSCRIPT_GENERIC        = 10
	INTRINSIC_TYPEALIAS                = 11
	INTRINSIC_PREP_RERAISE_STAR        = 1
	INTRINSIC_TYPEVAR_WITH_BOUND       = 2
	INTRINSIC_TYPEVAR_WITH_CONSTRAINTS = 3
	INTRINSIC_SET_FUNCTION_TYPE_PARAMS = 4
	INTRINSIC_SET_TYPEPARAM_DEFAULT    = 5
)

type indexedStrings struct {
	index map[string]int
	order []string
}

func newIndexedStrings() *indexedStrings { return &indexedStrings{index: make(map[string]int)} }
func (d *indexedStrings) add(s string) int {
	if i, ok := d.index[s]; ok {
		return i
	}
	i := len(d.order)
	d.index[s] = i
	d.order = append(d.order, s)
	return i
}

// addAt is _PyCompile_DictAddObj for a metadata dict whose values are not
// zero-based insertion ordinals (u_freevars in particular). Insertion order
// and the integer value are independent in CPython's dicts.
func (d *indexedStrings) addAt(s string, i int) int {
	if old, ok := d.index[s]; ok {
		return old
	}
	d.index[s] = i
	d.order = append(d.order, s)
	return i
}
func (d *indexedStrings) get(s string) (int, bool) { i, ok := d.index[s]; return i, ok }

type constTable struct {
	index map[string]int
	order []bytecode.Const
	// codes holds the indexes in order of the code constants, which the
	// merge of equal code objects compares (code_richcompare). A table that
	// has more than maxScannedCodes of them also indexes them by name and
	// first line in byCode, as a module with many functions would otherwise
	// compare each new code object with all the others.
	codes  []int
	byCode map[codeKey][]int
}

const maxScannedCodes = 8

type codeKey struct {
	name string
	line int
}

func newConstTable() *constTable { return &constTable{index: make(map[string]int)} }
func (t *constTable) add(c bytecode.Const) int {
	key := constKey(c)
	if i, ok := t.index[key]; ok {
		return i
	}
	if c.Kind == bytecode.ConstCode && c.Code != nil {
		// CPython's constant cache merges equal code objects
		// (code_richcompare, through _PyCode_ConstantKey): the code of a
		// finally block that is compiled again for each of its exits, or of
		// a generator expression that an optimized call compiles twice, is
		// one constant.
		//
		// orochi: the key of a code constant is its address, so the merged
		// object gets no key: the table does not keep it, and once it is
		// collected another code object can be allocated at its address.
		if i, ok := t.sameCode(c.Code); ok {
			return i
		}
	}
	i := len(t.order)
	t.index[key] = i
	t.order = append(t.order, c)
	if c.Kind == bytecode.ConstCode && c.Code != nil {
		t.codes = append(t.codes, i)
		if t.byCode != nil {
			ck := codeKey{c.Code.Name, c.Code.FirstLineNo}
			t.byCode[ck] = append(t.byCode[ck], i)
		} else if len(t.codes) > maxScannedCodes {
			t.byCode = make(map[codeKey][]int)
			for _, j := range t.codes {
				o := t.order[j].Code
				ck := codeKey{o.Name, o.FirstLineNo}
				t.byCode[ck] = append(t.byCode[ck], j)
			}
		}
	}
	return i
}

// sameCode returns the index of the code constant that equals code.
func (t *constTable) sameCode(code *bytecode.Code) (int, bool) {
	if t.byCode != nil {
		for _, i := range t.byCode[codeKey{code.Name, code.FirstLineNo}] {
			if codeEqual(t.order[i].Code, code) {
				return i, true
			}
		}
		return 0, false
	}
	for _, i := range t.codes {
		if codeEqual(t.order[i].Code, code) {
			return i, true
		}
	}
	return 0, false
}

// codeEqual is code_richcompare: two code objects are equal when their
// names, flags, line, variables, constants, names, instructions, positions
// (the line table) and exception table are. The cheap fields come first, as
// most code objects that are added differ in them.
func codeEqual(a, b *bytecode.Code) bool {
	if a == b {
		return true
	}
	if a.Name != b.Name || a.FirstLineNo != b.FirstLineNo || a.Flags != b.Flags ||
		a.ArgCount != b.ArgCount || a.PosOnlyArgCount != b.PosOnlyArgCount ||
		a.KwOnlyArgCount != b.KwOnlyArgCount || a.NRegs != b.NRegs ||
		a.QualName != b.QualName || a.Filename != b.Filename ||
		len(a.Instrs) != len(b.Instrs) || len(a.Consts) != len(b.Consts) {
		return false
	}
	if !slices.Equal(a.LocalsPlusNames, b.LocalsPlusNames) || !slices.Equal(a.LocalsPlusKinds, b.LocalsPlusKinds) ||
		!slices.Equal(a.Names, b.Names) || !slices.Equal(a.Instrs, b.Instrs) ||
		!slices.Equal(a.Positions, b.Positions) || !slices.Equal(a.Handlers, b.Handlers) {
		return false
	}
	return slices.EqualFunc(a.Consts, b.Consts, constEqual)
}

// constEqual compares two constants as their keys do: floats by their bits,
// so that 0.0 and -0.0 differ and a NaN equals itself.
func constEqual(a, b bytecode.Const) bool {
	if a.Kind != b.Kind || a.Bool != b.Bool || a.Int != b.Int || a.Str != b.Str ||
		math.Float64bits(a.Float) != math.Float64bits(b.Float) ||
		math.Float64bits(a.Imag) != math.Float64bits(b.Imag) {
		return false
	}
	if (a.Big == nil) != (b.Big == nil) || (a.Big != nil && a.Big.Cmp(b.Big) != 0) {
		return false
	}
	if (a.Code == nil) != (b.Code == nil) || (a.Code != nil && !codeEqual(a.Code, b.Code)) {
		return false
	}
	return slices.EqualFunc(a.Items, b.Items, constEqual)
}

// constKey is a structural constant key. orochi: this deliberately keeps
// int, float and complex constants distinct even when Python equality would
// merge numeric constants in CPython's cache; merging is semantically
// irrelevant except for object identity of large immutable constants. Tuple
// and frozenset structure is preserved recursively.
func constKey(c bytecode.Const) string {
	var b strings.Builder
	var write func(bytecode.Const)
	write = func(x bytecode.Const) {
		fmt.Fprintf(&b, "%02x;", x.Kind)
		switch x.Kind {
		case bytecode.ConstBool:
			fmt.Fprintf(&b, "%v;", x.Bool)
		case bytecode.ConstInt:
			if x.Big != nil {
				b.WriteString(x.Big.Text(16))
			} else {
				fmt.Fprintf(&b, "%x", x.Int)
			}
			b.WriteByte(';')
		case bytecode.ConstFloat:
			fmt.Fprintf(&b, "%x;%x;", x.Float, x.Imag)
		case bytecode.ConstComplex:
			fmt.Fprintf(&b, "%x;%x;", x.Float, x.Imag)
		case bytecode.ConstStr, bytecode.ConstBytes:
			fmt.Fprintf(&b, "%x;", []byte(x.Str))
		case bytecode.ConstTuple, bytecode.ConstFrozenset, bytecode.ConstSlice:
			for _, it := range x.Items {
				write(it)
			}
			b.WriteByte('.')
		case bytecode.ConstCode:
			fmt.Fprintf(&b, "%p;", x.Code)
		}
	}
	write(c)
	return b.String()
}

type codeUnitMetadata struct {
	name, qualname string
	consts         *constTable
	names          *indexedStrings
	varnames       *indexedStrings
	cellvars       *indexedStrings
	freevars       *indexedStrings
	fasthidden     map[string]bool
	argcount       int
	posonly        int
	kwonly         int
	firstlineno    int
}

// CO_MAXBLOCKS is the deepest static nesting of blocks within a function
// (Include/cpython/code.h).
const CO_MAXBLOCKS = 21

type fblocktype int

const (
	fblockWhileLoop fblocktype = iota
	fblockForLoop
	fblockTryExcept
	fblockFinallyTry
	fblockFinallyEnd
	fblockWith
	fblockAsyncWith
	fblockHandlerCleanup
	fblockPopValue
	fblockExceptionHandler
	fblockExceptionGroupHandler
	fblockAsyncComprehensionGenerator
	fblockStopIteration
)

type fblockinfo struct {
	typ     fblocktype
	block   label
	loc     location
	exit    label
	datum   any
	iterReg int32
	exitReg int32
	excReg  int32
	saveReg int32
	// ranges are the protected ranges that the block's POP_BLOCK ends when
	// a return, break or continue unwinds it (codegen_unwind_fblock).
	ranges []int
}

type compilerUnit struct {
	ste                          *symtable.PySTEntryObject
	scopeType                    int
	private                      string
	staticAttributes             map[string]bool
	deferredAnnotations          []ast.StmtTy
	conditionalAnnotationIndices []int
	nextConditionalAnnotation    int
	seq                          *instrSequence
	stashedSeq                   *instrSequence
	fblocks                      []fblockinfo
	inInlinedComp                int
	inlineCompVars               []map[string]bool
	inConditionalBlock           int
	metadata                     *codeUnitMetadata
	regs                         regAlloc
}

type compiler struct {
	filename       string
	st             *symtable.Symtable
	future         *symtable.PyFutureFeatures
	flags          int
	optimize       int
	interactive    bool
	src            []byte
	warn           pyerr.WarnExplicitFunc
	u              *compilerUnit
	stack          []*compilerUnit
	disableWarning int
	err            *pyerr.Exception
	// depth is the depth of the recursion of visitExpr (C's
	// Py_EnterRecursiveCall in codegen_visit_expr).
	depth int
}

func (c *compiler) error(loc location, format string, args ...any) *pyerr.Exception {
	if c.err != nil {
		return c.err
	}
	msg := fmt.Sprintf(format, args...)
	e := &pyerr.Exception{Type: "SyntaxError", Msg: msg, Located: true, Filename: c.filename,
		Lineno: loc.Lineno, Offset: loc.ColOffset + 1,
		EndLineno: loc.EndLineno, EndOffset: loc.EndColOffset + 1,
		EndLinenoSet: loc.EndLineno >= 0, EndOffsetSet: loc.EndColOffset >= 0}
	if line, ok := sourceLine(c.src, loc.Lineno); ok {
		e.Text = &line
	}
	c.err = e
	return e
}

func (c *compiler) systemError(format string, args ...any) *pyerr.Exception {
	if c.err == nil {
		c.err = pyerr.Newf("SystemError", format, args...)
	}
	return c.err
}

// warnAt is _PyCompile_Warn: it issues the SyntaxWarning msg at loc as
// _PyErr_EmitSyntaxWarning does, and returns nil or the exception raised
// instead.
func (c *compiler) warnAt(loc location, format string, args ...any) *pyerr.Exception {
	if c.disableWarning > 0 || c.warn == nil || c.err != nil {
		return c.err
	}
	msg := fmt.Sprintf(format, args...)
	if ex := c.warn("SyntaxWarning", msg, c.filename, loc.Lineno); ex != nil {
		if ex.Type == "SyntaxWarning" {
			/* Replace the SyntaxWarning exception with a SyntaxError
			   to get a more accurate error report */
			// _PyErr_RaiseSyntaxError(msg, filename, lineno,
			// col_offset + 1, end_lineno, end_col_offset + 1).
			e := &pyerr.Exception{Type: "SyntaxError", Msg: msg, Located: true, Filename: c.filename,
				Lineno: loc.Lineno, Offset: loc.ColOffset + 1,
				EndLineno: loc.EndLineno, EndOffset: loc.EndColOffset + 1,
				EndLinenoSet: true, EndOffsetSet: true}
			if line, ok := sourceLine(c.src, loc.Lineno); ok {
				e.Text = &line
			}
			ex = e
		}
		c.err = ex
	}
	return c.err
}

func sourceLine(src []byte, lineno int) (string, bool) {
	if lineno <= 0 || len(src) == 0 {
		return "", false
	}
	start, line := 0, 1
	for i, ch := range src {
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
		if ch == '\n' {
			line++
			start = i + 1
		}
	}
	if line == lineno && start <= len(src) {
		return string(src[start:]), true
	}
	return "", false
}

func dictbytype(symbols *symtable.PySTEntryObject, scopeType int64, flag int64, offset int) *indexedStrings {
	d := newIndexedStrings()
	keys := symbols.SteSymbols.Keys()
	sort.Strings(keys)
	for _, k := range keys {
		v, _ := symbols.SteSymbols.Get(k)
		if symtable.SYMBOL_TO_SCOPE(v) == scopeType || v&flag != 0 {
			d.index[k] = offset + len(d.order)
			d.order = append(d.order, k)
		}
	}
	return d
}

func (c *compiler) enterScope(name string, scopeType int, key any, lineno int, private string, argcount, posonly, kwonly int) bool {
	ste := symtable.PySymtableLookup(c.st, key)
	if ste == nil {
		c.systemError("missing symtable entry for %s", name)
		return false
	}
	md := &codeUnitMetadata{name: name, qualname: name, consts: newConstTable(), names: newIndexedStrings(),
		varnames: newIndexedStrings(), cellvars: dictbytype(ste, symtable.CELL, symtable.DEF_COMP_CELL, 0),
		fasthidden: make(map[string]bool), argcount: argcount, posonly: posonly, kwonly: kwonly, firstlineno: lineno}
	for _, v := range ste.SteVarnames {
		md.varnames.add(v)
	}
	if ste.SteNeedsClassClosure {
		md.cellvars.add("__class__")
	}
	if ste.SteNeedsClassdict {
		md.cellvars.add("__classdict__")
	}
	if ste.SteHasConditionalAnnotations {
		md.cellvars.add("__conditional_annotations__")
	}
	md.freevars = dictbytype(ste, symtable.FREE, symtable.DEF_FREE_CLASS, len(md.cellvars.order))
	u := &compilerUnit{ste: ste, scopeType: scopeType, private: private, seq: newInstrSequence(), metadata: md}
	if scopeType == COMPILE_SCOPE_CLASS {
		u.staticAttributes = make(map[string]bool)
	}
	if c.u != nil {
		c.stack = append(c.stack, c.u)
		if private == "" {
			u.private = c.u.private
		}
	}
	c.u = u
	if scopeType != COMPILE_SCOPE_MODULE {
		c.setQualname()
	}
	// orochi has no RESUME operation because register frames do not need its
	// stack-depth side effect. A leading NOP carries the same observable line
	// number (0 for modules, the definition line for functions and classes).
	resumeLine := lineno
	if scopeType == COMPILE_SCOPE_MODULE {
		resumeLine = 0
	}
	c.u.seq.emit(location{Lineno: resumeLine, EndLineno: resumeLine, ColOffset: 0, EndColOffset: 0}, bytecode.OpNop, 0, 0, 0, 0)
	return true
}

func (c *compiler) exitScope() {
	if len(c.stack) == 0 {
		c.u = nil
		return
	}
	c.u = c.stack[len(c.stack)-1]
	c.stack = c.stack[:len(c.stack)-1]
}

func (c *compiler) setQualname() {
	u := c.u
	if len(c.stack) == 0 {
		u.metadata.qualname = u.metadata.name
		return
	}
	parent := c.stack[len(c.stack)-1]
	if parent.scopeType == COMPILE_SCOPE_ANNOTATIONS {
		if len(c.stack) == 1 {
			u.metadata.qualname = u.metadata.name
			return
		}
		parent = c.stack[len(c.stack)-2]
	}
	forceGlobal := false
	if u.scopeType == COMPILE_SCOPE_FUNCTION || u.scopeType == COMPILE_SCOPE_ASYNC_FUNCTION || u.scopeType == COMPILE_SCOPE_CLASS {
		mangled := symtable.PyMangle(parent.private, u.metadata.name)
		scope := symtable.PySTGetScope(parent.ste, mangled)
		if scope == symtable.GLOBAL_EXPLICIT {
			forceGlobal = true
		}
	}
	base := ""
	if !forceGlobal {
		if parent.scopeType == COMPILE_SCOPE_FUNCTION || parent.scopeType == COMPILE_SCOPE_ASYNC_FUNCTION || parent.scopeType == COMPILE_SCOPE_LAMBDA {
			base = parent.metadata.qualname + ".<locals>."
		} else if parent.scopeType != COMPILE_SCOPE_MODULE && parent.metadata.qualname != "" {
			base = parent.metadata.qualname + "."
		}
	}
	u.metadata.qualname = base + u.metadata.name
}

func (c *compiler) maybeMangle(name string) string {
	return symtable.PyMaybeMangle(c.u.private, c.u.ste, name)
}
func (c *compiler) mangle(name string) string { return symtable.PyMangle(c.u.private, name) }

func (c *compiler) inlineCompVar(name string) bool {
	u := c.u
	for i := len(u.inlineCompVars) - 1; i >= 0; i-- {
		if u.inlineCompVars[i][name] {
			return true
		}
	}
	return false
}

func (c *compiler) hiddenFastReg(name string) int32 {
	c.u.metadata.fasthidden[name] = true
	return c.fastReg(name)
}

func (c *compiler) addConst(x bytecode.Const) int { return c.u.metadata.consts.add(x) }
func (c *compiler) addName(x string) int          { return c.u.metadata.names.add(x) }

// addopName is the co_names operand that codegen_addop_name (ADDOP_NAME)
// gives an instruction for the name o: o mangled by _PyCompile_MaybeMangle
// and added to the names. orochi: the opcode adjustments of
// codegen_addop_name (LOAD_METHOD and the LOAD_SUPER_ATTR forms in the low
// bits of the oparg) are orochi's separate operations and flags, chosen by
// each caller. ADDOP_N (codegen_addop_o) adds a name unmangled: addName.
func (c *compiler) addopName(o string) int32 {
	return int32(c.addName(c.maybeMangle(o)))
}

func constFromPython(v ast.ConstantValue) bytecode.Const {
	switch x := v.(type) {
	case ast.NoneType:
		return bytecode.Const{Kind: bytecode.ConstNone}
	case ast.EllipsisType:
		return bytecode.Const{Kind: bytecode.ConstEllipsis}
	case bool:
		return bytecode.Const{Kind: bytecode.ConstBool, Bool: x}
	case *big.Int:
		if x.IsInt64() {
			return bytecode.Const{Kind: bytecode.ConstInt, Int: x.Int64()}
		}
		return bytecode.Const{Kind: bytecode.ConstInt, Big: new(big.Int).Set(x)}
	case float64:
		return bytecode.Const{Kind: bytecode.ConstFloat, Float: x}
	case complex128:
		return bytecode.Const{Kind: bytecode.ConstComplex, Float: real(x), Imag: imag(x)}
	case ast.Str:
		return bytecode.Const{Kind: bytecode.ConstStr, Str: string(x)}
	case ast.Bytes:
		return bytecode.Const{Kind: bytecode.ConstBytes, Str: string(x)}
	case ast.ConstTuple:
		items := make([]bytecode.Const, len(x))
		for i, it := range x {
			items[i] = constFromPython(it)
		}
		return bytecode.Const{Kind: bytecode.ConstTuple, Items: items}
	case ast.ConstFrozenSet:
		items := make([]bytecode.Const, len(x))
		for i, it := range x {
			items[i] = constFromPython(it)
		}
		return bytecode.Const{Kind: bytecode.ConstFrozenset, Items: items}
	}
	return bytecode.Const{Kind: bytecode.ConstNone}
}

func tupleConstStrings(xs []string) bytecode.Const {
	items := make([]bytecode.Const, len(xs))
	for i, x := range xs {
		items[i] = bytecode.Const{Kind: bytecode.ConstStr, Str: x}
	}
	return bytecode.Const{Kind: bytecode.ConstTuple, Items: items}
}

func computeCodeFlags(c *compiler) int {
	ste := c.u.ste
	flags := 0
	if symtable.PySTIsFunctionLike(ste) {
		flags |= CO_NEWLOCALS | CO_OPTIMIZED
		if ste.SteNested != 0 {
			flags |= CO_NESTED
		}
		if ste.SteGenerator && !ste.SteCoroutine {
			flags |= CO_GENERATOR
		}
		if ste.SteGenerator && ste.SteCoroutine {
			flags |= CO_ASYNC_GENERATOR
		}
		if ste.SteVarargs {
			flags |= CO_VARARGS
		}
		if ste.SteVarkeywords {
			flags |= CO_VARKEYWORDS
		}
		if ste.SteHasDocstring {
			flags |= CO_HAS_DOCSTRING
		}
		if ste.SteMethod {
			flags |= CO_METHOD
		}
	}
	if ste.SteCoroutine && !ste.SteGenerator {
		flags |= CO_COROUTINE
	}
	flags |= c.flags & symtable.PyCF_MASK
	return flags
}

// removeUnusedConsts translates flowgraph.c remove_unused_consts. Constant
// zero is always retained because it may be the docstring. orochi: OpLoadNone
// is a specialized operation without a constant operand, so it conservatively
// marks the None constant used; emitLoadNone is the only producer and always
// installs that constant in the table.
func removeUnusedConsts(instrs []bytecode.Instr, consts []bytecode.Const) []bytecode.Const {
	n := len(consts)
	if n == 0 {
		return consts
	}
	used := make([]bool, n)
	used[0] = true
	noneIndex := -1
	for i, x := range consts {
		if x.Kind == bytecode.ConstNone {
			noneIndex = i
			break
		}
	}
	for _, in := range instrs {
		if in.Op == bytecode.OpLoadNone && noneIndex >= 0 {
			used[noneIndex] = true
		}
		kinds := bytecode.OperandKinds[in.Op]
		for field, kind := range kinds {
			if kind != bytecode.OperandConst {
				continue
			}
			var idx int32
			switch field {
			case 0:
				idx = in.A
			case 1:
				idx = in.B
			case 2:
				idx = in.C
			}
			if int(idx) >= 0 && int(idx) < n {
				used[idx] = true
			}
		}
	}
	remap := make([]int32, n)
	out := make([]bytecode.Const, 0, n)
	for i, x := range consts {
		if used[i] {
			remap[i] = int32(len(out))
			out = append(out, x)
		} else {
			remap[i] = -1
		}
	}
	if len(out) == n {
		return consts
	}
	for pc := range instrs {
		kinds := bytecode.OperandKinds[instrs[pc].Op]
		for field, kind := range kinds {
			if kind != bytecode.OperandConst {
				continue
			}
			switch field {
			case 0:
				instrs[pc].A = remap[instrs[pc].A]
			case 1:
				instrs[pc].B = remap[instrs[pc].B]
			case 2:
				instrs[pc].C = remap[instrs[pc].C]
			}
		}
	}
	return out
}

// nopOutInstructions turns the instructions marked in remove into NOPs that
// keep their positions. The caller then runs removeRedundantNopsAndJumps,
// which keeps a NOP only when it is the sole instruction of its line, as
// remove_redundant_nops does: a check that carried the line of a load in a
// multi-line expression (`f(a,\n b)`) would otherwise take the line, and
// its line event and co_lines entry, with it.
func nopOutInstructions(instrs []bytecode.Instr, positions []bytecode.Position, handlers []bytecode.Handler, remove []bool) ([]bytecode.Instr, []bytecode.Position, []bytecode.Handler) {
	for pc := range instrs {
		if remove[pc] {
			instrs[pc].Op = bytecode.OpNop
			instrs[pc].Flags = 0
			instrs[pc].A, instrs[pc].B, instrs[pc].C = 0, 0, 0
		}
	}
	return instrs, positions, handlers
}

// removeBoundArgumentChecks deletes LOAD_FAST_CHECKs of arguments that no
// DELETE_FAST can unbind. Arguments are bound by the call itself, so the
// check is dead work on every load. A delete anywhere in the function keeps
// every check of that argument, and so does the LOAD_FAST_AND_CLEAR of an
// inlined comprehension (a LoadNull of the argument's register): the
// comprehension's own variable of that name is unbound until its loop binds
// it. The conservative answer is smaller than a definite-assignment analysis
// and remains exact for the unbound cases.
func removeBoundArgumentChecks(instrs []bytecode.Instr, positions []bytecode.Position, handlers []bytecode.Handler, kinds []byte) ([]bytecode.Instr, []bytecode.Position, []bytecode.Handler) {
	deleted := make([]bool, len(kinds))
	for _, in := range instrs {
		if (in.Op == bytecode.OpDeleteFast || in.Op == bytecode.OpLoadNull) && int(in.A) >= 0 && int(in.A) < len(deleted) {
			deleted[in.A] = true
		}
	}
	remove := make([]bool, len(instrs))
	const argKinds = CO_FAST_ARG_POS | CO_FAST_ARG_KW | CO_FAST_ARG_VAR
	changed := false
	for pc, in := range instrs {
		if in.Op != bytecode.OpCheckFast || int(in.A) >= len(kinds) || deleted[in.A] || kinds[in.A]&argKinds == 0 {
			continue
		}
		remove[pc] = true
		changed = true
	}
	if !changed {
		return instrs, positions, handlers
	}
	return nopOutInstructions(instrs, positions, handlers, remove)
}

// removeRedundantFastChecks deletes LOAD_FAST_CHECKs whose local is
// definitely bound at that instruction. This is a must dataflow analysis
// over the whole control-flow graph, not only a basic block: arguments are
// bound by the call, an assignment makes a local bound, and DELETE_FAST,
// LOAD_FAST_AND_CLEAR (a LoadNull of a local) and STORE_FAST_MAYBE_NULL (a
// Move with the storeFastMaybeNull flag) are the instructions that can make
// it unbound again, as in flowgraph.c's scan_block_for_locals. Frame locals
// proxies can replace a value but deliberately cannot remove the fast local,
// so even arbitrary calls do not invalidate the boundness fact.
//
// Exception edges use the state before the protected instruction, not after
// it: the exception may occur before that instruction's write. That is
// conservative for assignments inside try bodies and exact for the raising
// instructions themselves.
func removeRedundantFastChecks(instrs []bytecode.Instr, positions []bytecode.Position, handlers []bytecode.Handler, kinds []byte) ([]bytecode.Instr, []bytecode.Position, []bytecode.Handler) {
	n := len(instrs)
	if n == 0 {
		return instrs, positions, handlers
	}
	nlocals := len(kinds)
	words := (nlocals + 63) / 64
	if words == 0 {
		words = 1
	}
	newBits := func() []uint64 { return make([]uint64, words) }
	copyBits := func(x []uint64) []uint64 { return append([]uint64(nil), x...) }
	setBit := func(x []uint64, r int32) { x[uint(r)/64] |= 1 << (uint(r) % 64) }
	clearBit := func(x []uint64, r int32) { x[uint(r)/64] &^= 1 << (uint(r) % 64) }
	hasBit := func(x []uint64, r int32) bool {
		return x[uint(r)/64]&(1<<(uint(r)%64)) != 0
	}

	inState := make([][]uint64, n)
	reached := make([]bool, n)
	entry := newBits()
	const argKinds = CO_FAST_ARG_POS | CO_FAST_ARG_KW | CO_FAST_ARG_VAR
	for r, kind := range kinds {
		if kind&argKinds != 0 {
			setBit(entry, int32(r))
		}
	}
	inState[0] = copyBits(entry)
	reached[0] = true
	queue := []int{0}

	merge := func(pc int, state []uint64) {
		if pc < 0 || pc >= n {
			return
		}
		if !reached[pc] {
			reached[pc] = true
			inState[pc] = copyBits(state)
			queue = append(queue, pc)
			return
		}
		changed := false
		for i := range inState[pc] {
			narrowed := inState[pc][i] & state[i]
			if narrowed != inState[pc][i] {
				inState[pc][i] = narrowed
				changed = true
			}
		}
		if changed {
			queue = append(queue, pc)
		}
	}

	for len(queue) != 0 {
		pc := queue[0]
		queue = queue[1:]
		pre := copyBits(inState[pc])
		post := copyBits(pre)
		in := instrs[pc]
		switch in.Op {
		case bytecode.OpMove:
			// Fast-local reads in the unoptimized input are preceded by their
			// checks, and every other temporary that reaches a normal Move is a
			// real Python object. Thus a completed Move binds its destination,
			// except the restore of an inlined comprehension's local, which
			// stores what LOAD_FAST_AND_CLEAR saved, NULL if it was unbound.
			if in.A >= 0 && int(in.A) < nlocals {
				if in.Flags&storeFastMaybeNull != 0 {
					clearBit(post, in.A)
				} else {
					setBit(post, in.A)
				}
			}
		case bytecode.OpLoadNull:
			// LOAD_FAST_AND_CLEAR's clearing of the local.
			if in.A >= 0 && int(in.A) < nlocals {
				clearBit(post, in.A)
			}
		case bytecode.OpCheckFast:
			// Normal completion of the check is itself a proof of boundness.
			if in.A >= 0 && int(in.A) < nlocals {
				setBit(post, in.A)
			}
		case bytecode.OpDeleteFast:
			if in.A >= 0 && int(in.A) < nlocals {
				clearBit(post, in.A)
			}
		}

		fallsThrough := true
		switch in.Op {
		case bytecode.OpJump, bytecode.OpJumpBackward:
			merge(int(in.A), post)
			fallsThrough = false
		case bytecode.OpJumpIfTrue, bytecode.OpJumpIfFalse, bytecode.OpJumpIfNone, bytecode.OpJumpIfNotNone:
			merge(int(in.B), post)
		case bytecode.OpForIter, bytecode.OpSend:
			merge(int(in.C), post)
		case bytecode.OpReturn, bytecode.OpRaise, bytecode.OpReraise:
			fallsThrough = false
		}
		if fallsThrough {
			merge(pc+1, post)
		}
		// An exception in the protected interval can happen before this
		// instruction has written anything. Intersecting the pre-instruction
		// states is the safe must-analysis edge for its handler.
		for _, h := range handlers {
			if int(h.Start) <= pc && pc < int(h.End) {
				merge(int(h.Target), pre)
			}
		}
	}

	remove := make([]bool, n)
	changed := false
	for pc, in := range instrs {
		if in.Op != bytecode.OpCheckFast || !reached[pc] || in.A < 0 || int(in.A) >= nlocals {
			continue
		}
		if hasBit(inState[pc], in.A) {
			remove[pc] = true
			changed = true
		}
	}
	if !changed {
		return instrs, positions, handlers
	}
	return nopOutInstructions(instrs, positions, handlers, remove)
}

// assembleCodeUnit translates assemble.c's compute_localsplus_info and then
// shifts temporary, cell and free operands into the final frame layout.
func assembleCodeUnit(c *compiler) (*bytecode.Code, *pyerr.Exception) {
	u := c.u
	md := u.metadata
	instrs, positions, handlers, err := u.seq.resolve(md.consts.order)
	if err != nil {
		return nil, c.systemError("%s", err)
	}
	flags := computeCodeFlags(c)

	// Final localsplus layout. Cell and free logical indexes are the indexes
	// CPython assigns before fix_cell_offsets; the same adjustment is made here.
	nlocals := len(md.varnames.order)
	inVarnames := make(map[string]int, nlocals)
	for i, n := range md.varnames.order {
		inVarnames[n] = i
	}
	cellPos := make(map[int]int)
	cellNamePos := make(map[string]int)
	numdropped := 0
	maxpos := nlocals
	for logical, name := range md.cellvars.order {
		if pos, ok := inVarnames[name]; ok {
			numdropped++
			cellPos[logical] = pos
			cellNamePos[name] = pos
			continue
		}
		pos := logical + nlocals - numdropped
		cellPos[logical] = pos
		cellNamePos[name] = pos
		if pos+1 > maxpos {
			maxpos = pos + 1
		}
	}
	freePos := make(map[int]int)
	freeNamePos := make(map[string]int)
	for _, name := range md.freevars.order {
		// u_freevars values already count the cellvars present when each
		// free variable was inserted (compute_localsplus_info reads those
		// values directly). In particular they are not zero-based slice
		// ordinals, and dynamically inserted cellvars must not renumber them.
		logical := md.freevars.index[name]
		pos := logical + nlocals - numdropped
		freePos[logical] = pos
		freeNamePos[name] = pos
		if pos+1 > maxpos {
			maxpos = pos + 1
		}
	}
	nlocalsplus := maxpos

	patchReg := func(r int32) int32 {
		ri := int(r)
		switch {
		case ri >= freeRegBase:
			return int32(freePos[ri-freeRegBase])
		case ri >= cellRegBase:
			return int32(cellPos[ri-cellRegBase])
		case ri >= tempRegBase:
			return int32(nlocalsplus + ri - tempRegBase)
		}
		return r
	}
	for i := range instrs {
		kinds := bytecode.OperandKinds[instrs[i].Op]
		if kinds[0] == bytecode.OperandReg || kinds[0] == bytecode.OperandRegOpt {
			instrs[i].A = patchReg(instrs[i].A)
		}
		if kinds[1] == bytecode.OperandReg || kinds[1] == bytecode.OperandRegOpt {
			instrs[i].B = patchReg(instrs[i].B)
		}
		if kinds[2] == bytecode.OperandReg || kinds[2] == bytecode.OperandRegOpt {
			instrs[i].C = patchReg(instrs[i].C)
		}
	}
	for i := range handlers {
		handlers[i].Reg = patchReg(handlers[i].Reg)
	}

	names := make([]string, nlocalsplus)
	kinds := make([]byte, nlocalsplus)
	// Arguments and local variables, in the order in which code generation first
	// used them after the parameters (CPython's u_varnames dict).
	counts := []struct {
		count int
		kind  byte
	}{
		{md.posonly, CO_FAST_ARG_POS}, {md.argcount, CO_FAST_ARG_POS | CO_FAST_ARG_KW},
		{md.kwonly, CO_FAST_ARG_KW}, {boolInt(flags&CO_VARARGS != 0), CO_FAST_ARG_VAR | CO_FAST_ARG_POS},
		{boolInt(flags&CO_VARKEYWORDS != 0), CO_FAST_ARG_VAR | CO_FAST_ARG_KW}, {-1, 0},
	}
	max := 0
	pos := 0
	for _, ck := range counts {
		if ck.count < 0 {
			max = int(^uint(0) >> 1)
		} else {
			max += ck.count
		}
		for pos < max && pos < nlocals {
			name := md.varnames.order[pos]
			kind := byte(CO_FAST_LOCAL | ck.kind)
			if _, ok := md.fasthidden[name]; ok {
				kind |= CO_FAST_HIDDEN
			}
			if _, ok := cellNamePos[name]; ok {
				kind |= CO_FAST_CELL
			}
			names[pos], kinds[pos] = name, kind
			pos++
		}
	}
	for logical, name := range md.cellvars.order {
		if _, dup := inVarnames[name]; dup {
			continue
		}
		p := cellPos[logical]
		names[p], kinds[p] = name, CO_FAST_CELL
	}
	for _, name := range md.freevars.order {
		p := freeNamePos[name]
		names[p], kinds[p] = name, CO_FAST_FREE
	}

	if md.name == "__annotate__" && len(names) != 0 && names[0] == ".format" {
		// codegen.c rewrites the internal positional-only parameter name .format
		// to the public name format after assembling annotation functions.
		names[0] = "format"
	}
	instrs, positions, handlers = removeBoundArgumentChecks(instrs, positions, handlers, kinds)
	instrs, positions, handlers = removeRedundantFastChecks(instrs, positions, handlers, kinds)
	for pc := range instrs {
		// storeFastMaybeNull has had its reader.
		if instrs[pc].Op == bytecode.OpMove {
			instrs[pc].Flags &^= storeFastMaybeNull
		}
	}
	instrs, positions, handlers = removeRedundantNopsAndJumps(instrs, positions, handlers)
	resolveExitLines(instrs, positions, handlers, int32(md.firstlineno))

	constOrder := removeUnusedConsts(instrs, md.consts.order)
	co := &bytecode.Code{Name: md.name, QualName: md.qualname, Filename: c.filename,
		Flags: flags, ArgCount: md.posonly + md.argcount, PosOnlyArgCount: md.posonly,
		KwOnlyArgCount: md.kwonly, FirstLineNo: md.firstlineno,
		LocalsPlusNames: names, LocalsPlusKinds: kinds, NRegs: u.regs.max,
		Consts: append([]bytecode.Const(nil), constOrder...), Names: append([]string(nil), md.names.order...),
		Instrs: append([]bytecode.Instr(nil), instrs...), Positions: append([]bytecode.Position(nil), positions...),
		Handlers: handlers}
	if err := bytecode.Validate(co); err != nil {
		return nil, c.systemError("invalid bytecode in %s: %v", md.qualname, err)
	}
	bytecode.CompactRegisters(co)
	if err := bytecode.Validate(co); err != nil {
		return nil, c.systemError("invalid compacted bytecode in %s: %v", md.qualname, err)
	}
	return co, nil
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func (c *compiler) addReturnAtEnd(addNone bool) *pyerr.Exception {
	u := c.u
	// _PyCodegen_AddReturnAtEnd emits both instructions at NO_LOCATION. Any
	// line they need because they become a jump target is supplied later by
	// flowgraph.c's line propagation, not by copying the preceding source line.
	r := u.regs.alloc()
	if addNone {
		// LOAD_CONST(None) in CPython. The specialized register operation has no
		// constant operand, but None still occupies its ordinary co_consts slot.
		c.addConst(bytecode.Const{Kind: bytecode.ConstNone})
		u.seq.emit(noLocation, bytecode.OpLoadNone, 0, r, 0, 0)
	} else {
		u.seq.emit(noLocation, bytecode.OpLoadNull, 0, r, 0, 0)
	}
	u.seq.emit(noLocation, bytecode.OpReturn, 0, r, 0, 0)
	return nil
}

func (c *compiler) optimizeAndAssemble(addNone bool) (*bytecode.Code, *pyerr.Exception) {
	if ex := c.addReturnAtEnd(addNone); ex != nil {
		return nil, ex
	}
	return assembleCodeUnit(c)
}

// Compile compiles mod. mode is "exec", "eval" or "single" as compile()'s
// mode; flags are compile()'s flags (PyCF_* and CO_FUTURE_*); optimize is -1,
// 0, 1 or 2 as compile()'s. src is the source, for the locations of
// SyntaxErrors (may be nil).
func Compile(mod ast.ModTy, filename string, mode string, flags *int, optimize int, src []byte,
	warn pyerr.WarnExplicitFunc) (*bytecode.Code, *pyerr.Exception) {
	future, ex := symtable.PyFutureFromAST(mod, filename, src)
	if ex != nil {
		return nil, ex
	}
	base := 0
	if flags != nil {
		base = *flags
	}
	merged := future.FfFeatures | base
	future.FfFeatures = merged
	if flags != nil {
		*flags = merged
	}
	if optimize == -1 {
		optimize = 0
	}
	if ex := preprocess(mod, filename, optimize, merged, src, warn); ex != nil {
		return nil, ex
	}
	st, ex := symtable.PySymtableBuild(mod, filename, future, src)
	if ex != nil {
		return nil, ex
	}
	c := &compiler{filename: filename, st: st, future: future, flags: merged, optimize: optimize, src: src, warn: warn}
	if !c.enterScope("<module>", COMPILE_SCOPE_MODULE, mod, 1, "", 0, 0, 0) {
		return nil, c.err
	}
	var codeErr *pyerr.Exception
	switch m := mod.(type) {
	case *ast.Module:
		codeErr = c.codegenModule(moduleStartLocation(m.Body), m.Body, false)
	case *ast.Interactive:
		c.interactive = true
		codeErr = c.codegenModule(moduleStartLocation(m.Body), m.Body, true)
	case *ast.Expression:
		codeErr = c.codegenExpression(m.Body)
	default:
		codeErr = c.systemError("module kind %T should not be possible", mod)
	}
	if codeErr != nil {
		return nil, codeErr
	}
	if c.err != nil {
		return nil, c.err
	}
	co, ex := c.optimizeAndAssemble(mod.NodeKind() != ast.Expression_kind)
	c.exitScope()
	if ex != nil {
		return nil, ex
	}
	return co, nil
}

func moduleStartLocation(stmts []ast.StmtTy) location {
	if len(stmts) != 0 {
		return LOC(stmts[0])
	}
	return location{Lineno: 1, EndLineno: 1, ColOffset: 0, EndColOffset: 0}
}

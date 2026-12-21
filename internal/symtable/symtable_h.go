// Translated from CPython 3.15.3 Include/internal/pycore_symtable.h: the
// symbol-table types, block and scope constants, flags and macros.

package symtable

import (
	"github.com/i2y/orochi/internal/ast"
	"github.com/i2y/orochi/internal/pyerr"
)

// PyBlockTy is CPython's _Py_block_ty.
type PyBlockTy int

type _Py_block_ty = PyBlockTy

const (
	FunctionBlock PyBlockTy = iota
	ClassBlock
	ModuleBlock
	// Used for annotations. If 'from __future__ import annotations' is active,
	// annotation blocks cannot bind names and are not evaluated. Otherwise, they
	// are lazily evaluated (see PEP 649).
	AnnotationBlock

	// The block to enter when processing a "type" (PEP 695) construction,
	// e.g., "type MyGeneric[T] = list[T]".
	TypeAliasBlock
	// The block to enter when processing a "generic" (PEP 695) object,
	// e.g., "def foo[T](): pass" or "class A[T]: pass".
	TypeParametersBlock
	// The block to enter when processing the bound, the constraint tuple
	// or the default value of a single "type variable" in the formal sense.
	TypeVariableBlock
)

// PyComprehensionTy is CPython's _Py_comprehension_ty.
type PyComprehensionTy int

type _Py_comprehension_ty = PyComprehensionTy

const (
	NoComprehension     PyComprehensionTy = 0
	ListComprehension   PyComprehensionTy = 1
	DictComprehension   PyComprehensionTy = 2
	SetComprehension    PyComprehensionTy = 3
	GeneratorExpression PyComprehensionTy = 4
)

// PySourceLocation is CPython's _Py_SourceLocation. Columns are byte offsets
// in the UTF-8 source, as they are in CPython's AST.
type PySourceLocation struct {
	Lineno       int
	EndLineno    int
	ColOffset    int
	EndColOffset int
}

type _Py_SourceLocation = PySourceLocation

// SRC_LOCATION_FROM_AST is the C macro of the same name.
func SRC_LOCATION_FROM_AST[N interface{ GetLoc() *ast.Loc }](n N) PySourceLocation {
	loc := n.GetLoc()
	return PySourceLocation{
		Lineno:       loc.Lineno,
		EndLineno:    loc.EndLineno,
		ColOffset:    loc.ColOffset,
		EndColOffset: loc.EndColOffset,
	}
}

var NO_LOCATION = PySourceLocation{-1, -1, -1, -1}
var NEXT_LOCATION = PySourceLocation{-2, -2, -2, -2}

// PyFutureFeatures is CPython's _PyFutureFeatures.
type PyFutureFeatures struct {
	FfFeatures int
	FfLocation PySourceLocation
}

type _PyFutureFeatures = PyFutureFeatures

// directive is one item of ste_directives: a mangled name and its statement's
// location.
type directive struct {
	name         string
	lineno       int
	colOffset    int
	endLineno    int
	endColOffset int
}

// Symtable is CPython's struct symtable.
type Symtable struct {
	StFilename string
	StCur      *PySTEntryObject
	StTop      *PySTEntryObject
	StBlocks   map[uint64]*PySTEntryObject
	StStack    []*PySTEntryObject
	StGlobal   *orderedMap[int64]
	StNblocks  int
	StPrivate  string // empty for C's NULL; class names are never empty
	StFuture   *PyFutureFeatures

	// orochi: CPython derives every key from a pointer and then casts it to
	// an integer object. Go pointers to AST nodes cannot be incremented, so
	// each distinct key is given an even synthetic integer. As in CPython,
	// key+1 is therefore guaranteed not to collide with another key.
	stKeyIDs    map[any]uint64
	stNextKeyID uint64
	stSource    []byte

	err *pyerr.Exception

	// recursionDepth is the depth of the recursion of the visitors that
	// count it (enterRecursive in symtable.go).
	recursionDepth int
}

type symtable = Symtable

// typeParamsSeqKey is the key of the asdl_type_param_seq of owner.
//
// orochi: CPython uses the address of the sequence object. orochi's AST
// stores type parameters as a Go slice field, which has no stable identity of
// its own, so the owner statement plus this wrapper is the sequence key.
type typeParamsSeqKey struct {
	owner ast.Node
}

// TypeParamsSeqKey returns the symtable key of owner's type-param sequence.
func TypeParamsSeqKey(owner ast.Node) any { return typeParamsSeqKey{owner: owner} }

// PySTEntryObject is CPython's PySTEntryObject.
type PySTEntryObject struct {
	SteId           uint64
	SteSymbols      *orderedMap[int64]
	SteName         string
	SteVarnames     []string
	SteChildren     []*PySTEntryObject
	SteDirectives   []directive
	SteMangledNames *pySet

	SteType         PyBlockTy
	SteScopeInfo    string
	SteFunctionName string // annotation blocks: the corresponding function's name; empty for C's NULL

	SteNested                    int
	SteGenerator                 bool
	SteCoroutine                 bool
	SteAnnotationsUsed           bool
	SteComprehension             PyComprehensionTy
	SteVarargs                   bool
	SteVarkeywords               bool
	SteReturnsValue              bool
	SteNeedsClassClosure         bool
	SteNeedsClassdict            bool
	SteCompInlined               bool
	SteCompIterTarget            bool
	SteCanSeeClassScope          bool
	SteHasDocstring              bool
	SteMethod                    bool
	SteHasConditionalAnnotations bool
	SteInConditionalBlock        bool
	SteInTryBlock                bool
	SteInUnevaluatedAnnotation   bool
	SteCompIterExpr              int
	SteLoc                       PySourceLocation
	SteAnnotationBlock           *PySTEntryObject
	SteTable                     *Symtable
}

// Flags for def-use information.
const (
	DEF_GLOBAL     = 1       /* global stmt */
	DEF_LOCAL      = 2       /* assignment in code block */
	DEF_PARAM      = 2 << 1  /* formal parameter */
	DEF_NONLOCAL   = 2 << 2  /* nonlocal stmt */
	USE            = 2 << 3  /* name is used */
	DEF_FREE_CLASS = 2 << 5  /* free variable from class's method */
	DEF_IMPORT     = 2 << 6  /* assignment occurred via import */
	DEF_ANNOT      = 2 << 7  /* this name is annotated */
	DEF_COMP_ITER  = 2 << 8  /* this name is a comprehension iteration variable */
	DEF_TYPE_PARAM = 2 << 9  /* this name is a type parameter */
	DEF_COMP_CELL  = 2 << 10 /* this name is a cell in an inlined comprehension */

	DEF_BOUND = DEF_LOCAL | DEF_PARAM | DEF_IMPORT
)

const (
	SCOPE_OFFSET = 12
	SCOPE_MASK   = DEF_GLOBAL | DEF_LOCAL | DEF_PARAM | DEF_NONLOCAL
)

// SYMBOL_TO_SCOPE is the C macro of the same name.
func SYMBOL_TO_SCOPE(s int64) int64 { return (s >> SCOPE_OFFSET) & SCOPE_MASK }

const (
	LOCAL           = 1
	GLOBAL_EXPLICIT = 2
	GLOBAL_IMPLICIT = 3
	FREE            = 4
	CELL            = 5
)

// keyID returns the synthetic integer key of key.
func (st *Symtable) keyID(key any) uint64 {
	switch k := key.(type) {
	case uint64:
		return k
	case int:
		return uint64(k)
	case uintptr:
		return uint64(k)
	}
	if id, ok := st.stKeyIDs[key]; ok {
		return id
	}
	id := st.stNextKeyID
	st.stNextKeyID += 2
	st.stKeyIDs[key] = id
	return id
}

// KeyID is the exported spelling of keyID for the compiler. It is the value
// that CPython forms by casting a symtable key pointer to an integer; because
// object keys step by two, KeyID(key)+1 is the distinct annotation-scope key
// used by C as (void *)((uintptr_t)key + 1).
func (st *Symtable) KeyID(key any) uint64 { return st.keyID(key) }

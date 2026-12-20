// Translated from CPython 3.14.6 Python/symtable.c: building the symbol
// tables, scope analysis, entry lookup and private-name mangling.

package symtable

import (
	"fmt"
	"strings"

	"github.com/i2y/orochi/internal/ast"
	"github.com/i2y/orochi/internal/pyerr"
)

/* error strings used for warnings */
const (
	GLOBAL_PARAM          = "name '%s' is parameter and global"
	NONLOCAL_PARAM        = "name '%s' is parameter and nonlocal"
	GLOBAL_AFTER_ASSIGN   = "name '%s' is assigned to before global declaration"
	NONLOCAL_AFTER_ASSIGN = "name '%s' is assigned to before nonlocal declaration"
	GLOBAL_AFTER_USE      = "name '%s' is used prior to global declaration"
	NONLOCAL_AFTER_USE    = "name '%s' is used prior to nonlocal declaration"
	GLOBAL_ANNOT          = "annotated name '%s' can't be global"
	NONLOCAL_ANNOT        = "annotated name '%s' can't be nonlocal"

	IMPORT_STAR_WARNING = "import * only allowed at module level"

	NAMED_EXPR_COMP_IN_CLASS            = "assignment expression within a comprehension cannot be used in a class body"
	NAMED_EXPR_COMP_IN_TYPEVAR_BOUND    = "assignment expression within a comprehension cannot be used in a TypeVar bound"
	NAMED_EXPR_COMP_IN_TYPEALIAS        = "assignment expression within a comprehension cannot be used in a type alias"
	NAMED_EXPR_COMP_IN_TYPEPARAM        = "assignment expression within a comprehension cannot be used within the definition of a generic"
	NAMED_EXPR_COMP_CONFLICT            = "assignment expression cannot rebind comprehension iteration variable '%s'"
	NAMED_EXPR_COMP_INNER_LOOP_CONFLICT = "comprehension inner loop cannot rebind assignment expression target '%s'"
	NAMED_EXPR_COMP_ITER_EXPR           = "assignment expression cannot be used in a comprehension iterable expression"

	ANNOTATION_NOT_ALLOWED              = "%s cannot be used within an annotation"
	EXPR_NOT_ALLOWED_IN_TYPE_VARIABLE   = "%s cannot be used within %s"
	EXPR_NOT_ALLOWED_IN_TYPE_ALIAS      = "%s cannot be used within a type alias"
	EXPR_NOT_ALLOWED_IN_TYPE_PARAMETERS = "%s cannot be used within the definition of a generic"

	DUPLICATE_TYPE_PARAM = "duplicate type parameter '%s'"
	DUPLICATE_PARAMETER  = "duplicate parameter '%s' in function definition"

	ASYNC_WITH_OUTSIDE_ASYNC_FUNC = "'async with' outside async function"
	ASYNC_FOR_OUTSIDE_ASYNC_FUNC  = "'async for' outside async function"
)

func LOCATION[N interface{ GetLoc() *ast.Loc }](x N) PySourceLocation {
	return SRC_LOCATION_FROM_AST(x)
}

func IS_ASYNC_DEF(st *Symtable) bool {
	return st.StCur.SteType == FunctionBlock && st.StCur.SteCoroutine
}

func ste_new(st *Symtable, name string, block PyBlockTy, key any, loc PySourceLocation) *PySTEntryObject {
	id := st.keyID(key)
	ste := &PySTEntryObject{
		SteTable:   st,
		SteId:      id,
		SteName:    name,
		SteSymbols: newOrderedMap[int64](),
		SteType:    block,
		SteLoc:     loc,
	}
	if st.StCur != nil && (st.StCur.SteNested != 0 || _PyST_IsFunctionLike(st.StCur)) {
		ste.SteNested = 1
	}
	if st.StCur != nil && st.StCur.SteType == ClassBlock && block == FunctionBlock {
		ste.SteMethod = true
	}
	st.StBlocks[id] = ste
	return ste
}

func symtable_new() *Symtable {
	return &Symtable{
		StBlocks:    make(map[uint64]*PySTEntryObject),
		stKeyIDs:    make(map[any]uint64),
		stNextKeyID: 2,
	}
}

func (st *Symtable) raiseSyntax(msg string, loc PySourceLocation) bool {
	if st.err == nil {
		st.err = syntaxErrorAt(msg, st.StFilename, loc, stSource(st))
	}
	return false
}

func (st *Symtable) raiseSystem(msg string) bool {
	if st.err == nil {
		st.err = pyerr.New("RuntimeError", msg)
	}
	return false
}

func (st *Symtable) setErrorLocation(loc PySourceLocation) {
	if st.err == nil || st.err.Type != "SyntaxError" {
		return
	}
	at := syntaxErrorAt(st.err.Msg, st.StFilename, loc, stSource(st))
	st.err.Located = at.Located
	st.err.AttrsOnly = at.AttrsOnly
	st.err.Filename = at.Filename
	st.err.Lineno = at.Lineno
	st.err.Offset = at.Offset
	st.err.Text = at.Text
	st.err.EndLineno = at.EndLineno
	st.err.EndOffset = at.EndOffset
	st.err.EndLinenoSet = at.EndLinenoSet
	st.err.EndOffsetSet = at.EndOffsetSet
}

// stSource returns the optional source passed to the builder.
func stSource(st *Symtable) []byte {
	if st == nil || len(st.stSource) == 0 {
		return nil
	}
	return st.stSource
}

// _PySymtable_Build translates CPython's function of the same name. The
// optional source is used only for the text attribute of SyntaxError.
//
// orochi: because identifiers beginning with '_' are not exported by Go,
// PySymtableBuild is the exported spelling used by other packages.
func _PySymtable_Build(mod ast.ModTy, filename string, future *PyFutureFeatures, source ...[]byte) (*Symtable, *pyerr.Exception) {
	st := symtable_new()
	if len(source) != 0 {
		st.stSource = source[0]
	}
	st.StFilename = filename
	st.StFuture = future

	loc0 := PySourceLocation{0, 0, 0, 0}
	if !symtable_enter_block(st, "top", ModuleBlock, mod, loc0) {
		return nil, st.err
	}
	st.StTop = st.StCur
	switch m := mod.(type) {
	case *ast.Module:
		if _PyAST_GetDocString(m.Body) {
			st.StCur.SteHasDocstring = true
		}
		for _, s := range m.Body {
			if !symtable_visit_stmt(st, s) {
				goto error
			}
		}
	case *ast.Expression:
		if !symtable_visit_expr(st, m.Body) {
			goto error
		}
	case *ast.Interactive:
		for _, s := range m.Body {
			if !symtable_visit_stmt(st, s) {
				goto error
			}
		}
	case *ast.FunctionType:
		st.err = pyerr.New("RuntimeError", "this compiler does not handle FunctionTypes")
		goto error
	}
	if !symtable_exit_block(st) {
		return nil, st.err
	}
	/* Make the second symbol analysis pass */
	if symtable_analyze(st) {
		return st, nil
	}
	return nil, st.err

error:
	symtable_exit_block(st)
	if st.err == nil {
		st.err = pyerr.New("SystemError", "symbol table construction failed without an exception")
	}
	return nil, st.err
}

// PySymtableBuild is the exported spelling of _PySymtable_Build.
func PySymtableBuild(mod ast.ModTy, filename string, future *PyFutureFeatures, source ...[]byte) (*Symtable, *pyerr.Exception) {
	return _PySymtable_Build(mod, filename, future, source...)
}

// _PySymtable_Lookup translates CPython's function of the same name. Keys
// that are AST nodes are their Go interface values (whose dynamic values are
// node pointers). Numeric keys pass through unchanged, so codegen can use
// uint64(parent.SteId)+1 for an annotation scope exactly as C uses the
// parent ste_id address plus one. It returns nil for an unknown entry.
func _PySymtable_Lookup(st *Symtable, key any) *PySTEntryObject {
	id := st.keyID(key)
	return st.StBlocks[id]
}

// PySymtableLookup is the exported spelling of _PySymtable_Lookup.
func PySymtableLookup(st *Symtable, key any) *PySTEntryObject {
	return _PySymtable_Lookup(st, key)
}

// _PySymtable_LookupOptional translates CPython's function of the same name.
func _PySymtable_LookupOptional(st *Symtable, key any) (*PySTEntryObject, bool) {
	id := st.keyID(key)
	ste, ok := st.StBlocks[id]
	return ste, ok
}

// PySymtableLookupOptional is the exported spelling of _PySymtable_LookupOptional.
func PySymtableLookupOptional(st *Symtable, key any) (*PySTEntryObject, bool) {
	return _PySymtable_LookupOptional(st, key)
}

func _PyST_GetSymbol(ste *PySTEntryObject, name string) int64 {
	v, ok := ste.SteSymbols.Get(name)
	if !ok {
		return 0
	}
	return v
}

func _PyST_GetScope(ste *PySTEntryObject, name string) int64 {
	return SYMBOL_TO_SCOPE(_PyST_GetSymbol(ste, name))
}

func _PyST_IsFunctionLike(ste *PySTEntryObject) bool {
	return ste.SteType == FunctionBlock ||
		ste.SteType == AnnotationBlock ||
		ste.SteType == TypeVariableBlock ||
		ste.SteType == TypeAliasBlock ||
		ste.SteType == TypeParametersBlock
}

func error_at_directive(ste *PySTEntryObject, name string) bool {
	st := ste.SteTable
	for _, data := range ste.SteDirectives {
		if data.name == name {
			st.setErrorLocation(PySourceLocation{
				Lineno:       data.lineno,
				ColOffset:    data.colOffset,
				EndLineno:    data.endLineno,
				EndColOffset: data.endColOffset,
			})
			return false
		}
	}
	return st.raiseSystem("BUG: internal directive bookkeeping broken")
}

/* Analyze raw symbol information to determine scope of each name. */

func setScope(scopes *orderedMap[int64], name string, scope int64) bool {
	scopes.Set(name, scope)
	return true
}

func analyze_name(ste *PySTEntryObject, scopes *orderedMap[int64], name string, flags int64,
	bound, local, free, globals, typeParams *pySet, classEntry *PySTEntryObject) bool {
	st := ste.SteTable
	if flags&DEF_GLOBAL != 0 {
		if flags&DEF_NONLOCAL != 0 {
			st.raiseSyntax(fmt.Sprintf("name '%s' is nonlocal and global", name), NO_LOCATION)
			return error_at_directive(ste, name)
		}
		setScope(scopes, name, GLOBAL_EXPLICIT)
		globals.Add(name)
		if bound != nil {
			bound.Discard(name)
		}
		return true
	}
	if flags&DEF_NONLOCAL != 0 {
		if bound == nil {
			st.raiseSyntax("nonlocal declaration not allowed at module level", NO_LOCATION)
			return error_at_directive(ste, name)
		}
		if !bound.Contains(name) {
			st.raiseSyntax(fmt.Sprintf("no binding for nonlocal '%s' found", name), NO_LOCATION)
			return error_at_directive(ste, name)
		}
		if typeParams.Contains(name) {
			st.raiseSyntax(fmt.Sprintf("nonlocal binding not allowed for type parameter '%s'", name), NO_LOCATION)
			return error_at_directive(ste, name)
		}
		setScope(scopes, name, FREE)
		free.Add(name)
		return true
	}
	if flags&DEF_BOUND != 0 {
		setScope(scopes, name, LOCAL)
		local.Add(name)
		globals.Discard(name)
		if flags&DEF_TYPE_PARAM != 0 {
			typeParams.Add(name)
		} else {
			typeParams.Discard(name)
		}
		return true
	}
	// If we were passed classEntry and the bound name is in that set, then the
	// name is potentially bound both by the immediately enclosing class
	// namespace and by an outer function namespace.
	if classEntry != nil && name != "__classdict__" {
		classFlags := _PyST_GetSymbol(classEntry, name)
		if classFlags&DEF_GLOBAL != 0 {
			setScope(scopes, name, GLOBAL_EXPLICIT)
			return true
		} else if classFlags&DEF_BOUND != 0 && classFlags&DEF_NONLOCAL == 0 {
			setScope(scopes, name, GLOBAL_IMPLICIT)
			return true
		}
	}
	/* If an enclosing block has a binding for this name, it is a free variable
	   rather than a global variable. */
	if bound != nil && bound.Contains(name) {
		setScope(scopes, name, FREE)
		free.Add(name)
		return true
	}
	/* If a parent has a global statement, then call it global explicit?  It
	   could also be global implicit. */
	if globals != nil && globals.Contains(name) {
		setScope(scopes, name, GLOBAL_IMPLICIT)
		return true
	}
	setScope(scopes, name, GLOBAL_IMPLICIT)
	return true
}

func is_free_in_any_child(entry *PySTEntryObject, key string) bool {
	for _, child := range entry.SteChildren {
		if _PyST_GetScope(child, key) == FREE {
			return true
		}
	}
	return false
}

func inline_comprehension(ste, comp *PySTEntryObject, scopes *orderedMap[int64], compFree, inlinedCells *pySet) bool {
	removeDunderClass := false
	removeDunderClassdict := false
	removeDunderCondAnnotations := false

	cont := true
	comp.SteSymbols.Items(func(k string, compFlags int64) bool {
		// skip comprehension parameter
		if compFlags&DEF_PARAM != 0 {
			return true
		}
		scope := SYMBOL_TO_SCOPE(compFlags)
		onlyFlags := compFlags & ((1 << SCOPE_OFFSET) - 1)
		if scope == CELL || onlyFlags&DEF_COMP_CELL != 0 {
			inlinedCells.Add(k)
		}
		existing, exists := ste.SteSymbols.Get(k)
		// __class__, __classdict__ and __conditional_annotations__ are not
		// allowed to be free through a class scope unless children scopes need it.
		if scope == FREE && ste.SteType == ClassBlock &&
			(k == "__class__" || k == "__classdict__" || k == "__conditional_annotations__") {
			scope = GLOBAL_IMPLICIT
			childNeedsFree := is_free_in_any_child(comp, k)
			if !childNeedsFree {
				compFree.Discard(k)
			}
			if k == "__class__" {
				removeDunderClass = true
			} else if k == "__conditional_annotations__" {
				removeDunderCondAnnotations = true
			} else {
				removeDunderClassdict = true
			}
		}
		if !exists {
			// name does not exist in scope, copy from comprehension
			ste.SteSymbols.Set(k, onlyFlags)
			scopes.Set(k, scope)
		} else {
			flags := existing
			// Propagate uses of enclosing bindings, but not class locals,
			// which are not visible to comprehensions.
			if scope == FREE && ste.SteType != ClassBlock && compFlags&USE != 0 && flags&USE == 0 {
				flags |= USE
				ste.SteSymbols.Set(k, flags)
			}
			if flags&DEF_BOUND != 0 && ste.SteType != ClassBlock {
				// free vars in comprehension that are locals in outer scope can
				// now simply be locals, unless they are free in comp children,
				// or if the outer scope is a class block
				if !is_free_in_any_child(comp, k) {
					compFree.Discard(k)
				}
			}
		}
		return cont
	})
	if removeDunderClass {
		comp.SteSymbols.Delete("__class__")
	}
	if removeDunderClassdict {
		comp.SteSymbols.Delete("__classdict__")
	}
	if removeDunderCondAnnotations {
		comp.SteSymbols.Delete("__conditional_annotations__")
	}
	return true
}

/*
If a name is defined in free and also in locals, then this block provides

	the binding for the free variable.
*/
func analyze_cells(scopes *orderedMap[int64], free, inlinedCells *pySet) bool {
	scopes.Items(func(name string, scope int64) bool {
		if scope != LOCAL {
			return true
		}
		if !free.Contains(name) && !inlinedCells.Contains(name) {
			return true
		}
		scopes.Set(name, CELL)
		free.Discard(name)
		return true
	})
	return true
}

func drop_class_free(ste *PySTEntryObject, free *pySet) bool {
	if free.Discard("__class__") {
		ste.SteNeedsClassClosure = true
	}
	if free.Discard("__classdict__") {
		ste.SteNeedsClassdict = true
	}
	if free.Discard("__conditional_annotations__") {
		ste.SteHasConditionalAnnotations = true
	}
	return true
}

/* Enter the final scope information into the ste_symbols dict. */
func update_symbols(symbols, scopes *orderedMap[int64], bound, free, inlinedCells *pySet, classflag bool) bool {
	/* Update scope information for all symbols in this scope */
	symbols.Items(func(name string, flags int64) bool {
		if inlinedCells.Contains(name) {
			flags |= DEF_COMP_CELL
		}
		scope, ok := scopes.Get(name)
		if !ok {
			return true
		}
		flags |= scope << SCOPE_OFFSET
		symbols.Set(name, flags)
		return true
	})

	/* Record not yet resolved free variables from children (if any) */
	vfree := int64(FREE << SCOPE_OFFSET)
	for _, name := range free.IterKeys() {
		v, exists := symbols.Get(name)
		/* Handle symbol that already exists in this scope */
		if exists {
			/* Handle a free variable in a method of the class that has the same
			   name as a local or global in the class scope. */
			if classflag {
				v |= DEF_FREE_CLASS
				symbols.Set(name, v)
			}
			/* It's a cell, or already free in this scope */
			continue
		}
		/* Handle global symbol */
		if bound != nil && !bound.Contains(name) {
			continue /* it's a global */
		}
		/* Propagate new free symbol up the lexical stack */
		symbols.Set(name, vfree)
	}
	return true
}

func analyze_child_block(entry *PySTEntryObject, bound, free, globals, typeParams *pySet,
	classEntry *PySTEntryObject) (*pySet, bool) {
	/* Copy the bound/global/free sets. These sets are used by all blocks
	   enclosed by the current block. The analyze_block() call modifies these
	   sets. */
	tempBound := newPySetFrom(bound)
	tempFree := newPySetFrom(free)
	tempGlobal := newPySetFrom(globals)
	tempTypeParams := newPySetFrom(typeParams)

	if !analyze_block(entry, tempBound, tempFree, tempGlobal, tempTypeParams, classEntry) {
		return nil, false
	}
	return tempFree, true
}

func analyze_block(ste *PySTEntryObject, bound, free, globals, typeParams *pySet,
	classEntry *PySTEntryObject) bool {
	local := newPySet()              /* collect new names bound in block */
	scopes := newOrderedMap[int64]() /* collect scopes defined for each name */
	newglobal := newPySet()
	newfree := newPySet()
	newbound := newPySet()
	inlinedCells := newPySet()

	/* Class namespace has no effect on names visible in nested functions, so
	   populate the global and bound sets to be passed to child blocks before
	   analyzing this one. */
	if ste.SteType == ClassBlock {
		/* Pass down known globals */
		newglobal.InPlaceOr(globals)
		/* Pass down previously bound symbols */
		if bound != nil {
			newbound.InPlaceOr(bound)
		}
	}

	cont := true
	ste.SteSymbols.Items(func(name string, flags int64) bool {
		if !analyze_name(ste, scopes, name, flags, bound, local, free, globals, typeParams, classEntry) {
			cont = false
		}
		return cont
	})
	if !cont {
		return false
	}

	/* Populate global and bound sets to be passed to children. */
	if ste.SteType != ClassBlock {
		/* Add function locals to bound set */
		if _PyST_IsFunctionLike(ste) {
			newbound.InPlaceOr(local)
		}
		/* Pass down previously bound symbols */
		if bound != nil {
			newbound.InPlaceOr(bound)
		}
		/* Pass down known globals */
		newglobal.InPlaceOr(globals)
	} else {
		/* Special-case __class__ and __classdict__ */
		newbound.Add("__class__")
		newbound.Add("__classdict__")
		newbound.Add("__conditional_annotations__")
	}

	/* Recursively call analyze_child_block() on each child block. */
	for _, entry := range ste.SteChildren {
		var newClassEntry *PySTEntryObject
		if entry.SteCanSeeClassScope {
			if ste.SteType == ClassBlock {
				newClassEntry = ste
			} else if classEntry != nil {
				newClassEntry = classEntry
			}
		}

		// we inline all non-generator-expression comprehensions,
		// except those in annotation scopes that are nested in classes
		inlineComp := entry.SteComprehension != NoComprehension &&
			!entry.SteGenerator &&
			!ste.SteCanSeeClassScope

		childFree, ok := analyze_child_block(entry, newbound, newfree, newglobal, typeParams, newClassEntry)
		if !ok {
			return false
		}
		if inlineComp {
			if !inline_comprehension(ste, entry, scopes, childFree, inlinedCells) {
				return false
			}
			entry.SteCompInlined = true
		}
		newfree.InPlaceOr(childFree)
	}

	/* Splice children of inlined comprehensions into our children list */
	for i := len(ste.SteChildren) - 1; i >= 0; i-- {
		entry := ste.SteChildren[i]
		if entry.SteCompInlined {
			children := append([]*PySTEntryObject(nil), entry.SteChildren...)
			ste.SteChildren = append(ste.SteChildren[:i], append(children, ste.SteChildren[i+1:]...)...)
		}
	}

	/* Check if any local variables must be converted to cell variables */
	if _PyST_IsFunctionLike(ste) {
		if !analyze_cells(scopes, newfree, inlinedCells) {
			return false
		}
	} else if ste.SteType == ClassBlock {
		if !drop_class_free(ste, newfree) {
			return false
		}
	}
	/* Records the results of the analysis in the symbol table entry */
	if !update_symbols(ste.SteSymbols, scopes, bound, newfree, inlinedCells,
		ste.SteType == ClassBlock || ste.SteCanSeeClassScope) {
		return false
	}

	free.InPlaceOr(newfree)
	return true
}

func symtable_analyze(st *Symtable) bool {
	free := newPySet()
	globals := newPySet()
	typeParams := newPySet()
	return analyze_block(st.StTop, nil, free, globals, typeParams, nil)
}

/* Block management. */

func symtable_exit_block(st *Symtable) bool {
	st.StCur = nil
	size := len(st.StStack)
	if size != 0 {
		st.StStack = st.StStack[:size-1]
		size--
		if size != 0 {
			st.StCur = st.StStack[size-1]
		}
	}
	return true
}

func symtable_enter_existing_block(st *Symtable, ste *PySTEntryObject, addToChildren bool) bool {
	st.StStack = append(st.StStack, ste)
	prev := st.StCur
	/* bpo-37757: For now, disallow *all* assignment expressions in the
	 * outermost iterator expression of a comprehension, even those inside
	 * a nested comprehension or a lambda expression.
	 */
	if prev != nil {
		ste.SteCompIterExpr = prev.SteCompIterExpr
	}
	/* No need to inherit ste_mangled_names in classes, where all names are
	 * mangled. */
	if prev != nil && prev.SteMangledNames != nil && ste.SteType != ClassBlock {
		ste.SteMangledNames = prev.SteMangledNames
	}
	/* The entry is owned by the stack. Borrow it for st_cur. */
	st.StCur = ste

	/* If "from __future__ import annotations" is active, annotation blocks
	 * shouldn't have any affect on the symbol table since in the compilation
	 * stage, they will all be transformed to strings. */
	if st.StFuture.FfFeatures&CO_FUTURE_ANNOTATIONS != 0 && ste.SteType == AnnotationBlock {
		return true
	}

	if ste.SteType == ModuleBlock {
		st.StGlobal = st.StCur.SteSymbols
	}

	if addToChildren && prev != nil {
		prev.SteChildren = append(prev.SteChildren, ste)
	}
	return true
}

func symtable_enter_block(st *Symtable, name string, block PyBlockTy, key any, loc PySourceLocation) bool {
	ste := ste_new(st, name, block, key, loc)
	if !symtable_enter_existing_block(st, ste, true) {
		return false
	}
	if block == AnnotationBlock || block == TypeVariableBlock || block == TypeAliasBlock {
		// We need to insert code that reads this "parameter" to the function.
		if !symtable_add_def(st, ".format", DEF_PARAM, loc) {
			symtable_exit_block(st)
			return false
		}
		if !symtable_add_def(st, ".format", USE, loc) {
			symtable_exit_block(st)
			return false
		}
	}
	return true
}

func symtable_lookup_entry(st *Symtable, ste *PySTEntryObject, name string) int64 {
	mangled := _Py_MaybeMangle(st.StPrivate, ste, name)
	return _PyST_GetSymbol(ste, mangled)
}

func symtable_lookup(st *Symtable, name string) int64 {
	return symtable_lookup_entry(st, st.StCur, name)
}

func symtable_add_def_helper(st *Symtable, name string, flag int, ste *PySTEntryObject, loc PySourceLocation) bool {
	mangled := _Py_MaybeMangle(st.StPrivate, st.StCur, name)
	dict := ste.SteSymbols
	val := int64(0)
	if old, ok := dict.Get(mangled); ok {
		val = old
		if flag&DEF_PARAM != 0 && val&DEF_PARAM != 0 {
			/* Is it better to use 'mangled' or 'name' here? */
			return st.raiseSyntax(fmt.Sprintf(DUPLICATE_PARAMETER, name), loc)
		}
		if flag&DEF_TYPE_PARAM != 0 && val&DEF_TYPE_PARAM != 0 {
			return st.raiseSyntax(fmt.Sprintf(DUPLICATE_TYPE_PARAM, name), loc)
		}
		val |= int64(flag)
	} else {
		val = int64(flag)
	}
	if ste.SteCompIterTarget {
		/* This name is an iteration variable in a comprehension, so check for
		 * a binding conflict with any named expressions. Otherwise, mark it as
		 * an iteration variable so subsequent named expressions can check for
		 * conflicts. */
		if val&(DEF_GLOBAL|DEF_NONLOCAL) != 0 {
			return st.raiseSyntax(fmt.Sprintf(NAMED_EXPR_COMP_INNER_LOOP_CONFLICT, name), loc)
		}
		val |= DEF_COMP_ITER
	}
	dict.Set(mangled, val)

	if flag&DEF_PARAM != 0 {
		ste.SteVarnames = append(ste.SteVarnames, mangled)
	} else if flag&DEF_GLOBAL != 0 {
		val = 0
		if old, ok := st.StGlobal.Get(mangled); ok {
			val = old
		}
		val |= int64(flag)
		st.StGlobal.Set(mangled, val)
	}
	return true
}

func check_name(st *Symtable, name string, loc PySourceLocation, ctx ast.ExprContextTy) bool {
	if ctx == ast.Store && name == "__debug__" {
		return st.raiseSyntax("cannot assign to __debug__", loc)
	}
	if ctx == ast.Del && name == "__debug__" {
		return st.raiseSyntax("cannot delete __debug__", loc)
	}
	return true
}

func check_keywords(st *Symtable, keywords []ast.KeywordTy) bool {
	for _, key := range keywords {
		if key.Arg != "" && !check_name(st, key.Arg, LOCATION(key), ast.Store) {
			return false
		}
	}
	return true
}

func check_kwd_patterns(st *Symtable, p *ast.MatchClass) bool {
	for i, attr := range p.KwdAttrs {
		loc := LOCATION(p.KwdPatterns[i])
		if !check_name(st, attr, loc, ast.Store) {
			return false
		}
	}
	return true
}

func symtable_add_def_ctx(st *Symtable, name string, flag int, loc PySourceLocation, ctx ast.ExprContextTy) bool {
	writeMask := DEF_PARAM | DEF_LOCAL | DEF_IMPORT
	if flag&writeMask != 0 && !check_name(st, name, loc, ctx) {
		return false
	}
	if flag&DEF_TYPE_PARAM != 0 && st.StCur.SteMangledNames != nil {
		st.StCur.SteMangledNames.Add(name)
	}
	return symtable_add_def_helper(st, name, flag, st.StCur, loc)
}

func symtable_add_def(st *Symtable, name string, flag int, loc PySourceLocation) bool {
	ctx := ast.Store
	if flag == USE {
		ctx = ast.Load
	}
	return symtable_add_def_ctx(st, name, flag, loc, ctx)
}

func symtable_enter_type_param_block(st *Symtable, name string, key any, hasDefaults, hasKwdefaults bool,
	kind ast.Kind, loc PySourceLocation) bool {
	currentType := st.StCur.SteType
	if !symtable_enter_block(st, name, TypeParametersBlock, key, loc) {
		return false
	}
	if currentType == ClassBlock {
		st.StCur.SteCanSeeClassScope = true
		if !symtable_add_def(st, "__classdict__", USE, loc) {
			goto error
		}
	}
	if kind == ast.ClassDef_kind {
		// It gets "set" when we create the type params tuple and
		// "used" when we build up the bases.
		if !symtable_add_def(st, ".type_params", DEF_LOCAL, loc) {
			goto error
		}
		if !symtable_add_def(st, ".type_params", USE, loc) {
			goto error
		}
		// This is used for setting the generic base
		if !symtable_add_def(st, ".generic_base", DEF_LOCAL, loc) {
			goto error
		}
		if !symtable_add_def(st, ".generic_base", USE, loc) {
			goto error
		}
	}
	if hasDefaults {
		if !symtable_add_def(st, ".defaults", DEF_PARAM, loc) {
			goto error
		}
	}
	if hasKwdefaults {
		if !symtable_add_def(st, ".kwdefaults", DEF_PARAM, loc) {
			goto error
		}
	}
	return true

error:
	symtable_exit_block(st)
	return false
}

func enter_conditional_block(st *Symtable) bool {
	inConditionalBlock := st.StCur.SteInConditionalBlock
	st.StCur.SteInConditionalBlock = true
	return inConditionalBlock
}

func leave_conditional_block(st *Symtable, inConditionalBlock bool) {
	st.StCur.SteInConditionalBlock = inConditionalBlock
}

func enter_try_block(st *Symtable) bool {
	inTryBlock := st.StCur.SteInTryBlock
	st.StCur.SteInTryBlock = true
	return inTryBlock
}

func leave_try_block(st *Symtable, inTryBlock bool) {
	st.StCur.SteInTryBlock = inTryBlock
}

// check_lazy_import_context reports whether a lazy import is valid in the
// current scope, and raises its SyntaxError when it is not.
func check_lazy_import_context(st *Symtable, stmt ast.StmtTy, importType string) bool {
	if st.StCur.SteInTryBlock {
		return st.raiseSyntax(fmt.Sprintf("lazy %s not allowed inside try/except blocks", importType), LOCATION(stmt))
	}
	if st.StCur.SteType == FunctionBlock {
		return st.raiseSyntax(fmt.Sprintf("lazy %s not allowed inside functions", importType), LOCATION(stmt))
	}
	if st.StCur.SteType == ClassBlock {
		return st.raiseSyntax(fmt.Sprintf("lazy %s not allowed inside classes", importType), LOCATION(stmt))
	}
	return true
}

func symtable_record_directive(st *Symtable, name string, loc PySourceLocation) bool {
	mangled := _Py_MaybeMangle(st.StPrivate, st.StCur, name)
	st.StCur.SteDirectives = append(st.StCur.SteDirectives, directive{
		name:         mangled,
		lineno:       loc.Lineno,
		colOffset:    loc.ColOffset,
		endLineno:    loc.EndLineno,
		endColOffset: loc.EndColOffset,
	})
	return true
}

func has_kwonlydefaults(kwonlyargs []ast.ArgTy, kwDefaults []ast.ExprTy) bool {
	for i := range kwonlyargs {
		if i < len(kwDefaults) && kwDefaults[i] != nil {
			return true
		}
	}
	return false
}

func check_import_from(st *Symtable, s *ast.ImportFrom) bool {
	fut := st.StFuture.FfLocation
	if s.Module != "" && s.Level == 0 && s.Module == "__future__" &&
		((s.Lineno > fut.Lineno) ||
			(s.Lineno == fut.EndLineno && s.ColOffset > fut.EndColOffset)) {
		return st.raiseSyntax("from __future__ imports must occur at the beginning of the file", LOCATION(s))
	}
	return true
}

func allows_top_level_await(st *Symtable) bool {
	return st.StFuture.FfFeatures&PyCF_ALLOW_TOP_LEVEL_AWAIT != 0 &&
		st.StCur.SteType == ModuleBlock
}

func maybe_set_ste_coroutine_for_module(st *Symtable, s ast.StmtTy) {
	if allows_top_level_await(st) {
		st.StCur.SteCoroutine = true
	}
}

// enterRecursive is C's ENTER_RECURSIVE (Py_EnterRecursiveCall(" during
// compilation")) in symtable_visit_stmt, symtable_visit_expr,
// symtable_visit_type_param and symtable_visit_pattern: it counts a level of
// their recursion, or returns false with RecursionError at
// pyerr.CompileRecursionLimit, where Go's stack stands in for C's.
// leaveRecursive is LEAVE_RECURSIVE.
func (st *Symtable) enterRecursive() bool {
	if st.recursionDepth >= pyerr.CompileRecursionLimit {
		if st.err == nil {
			st.err = pyerr.CompileRecursionError()
		}
		return false
	}
	st.recursionDepth++
	return true
}

func (st *Symtable) leaveRecursive() { st.recursionDepth-- }

func symtable_visit_stmt(st *Symtable, s ast.StmtTy) bool {
	if !st.enterRecursive() {
		return false
	}
	defer st.leaveRecursive()
	switch s := s.(type) {
	case *ast.FunctionDef:
		if !symtable_add_def(st, s.Name, DEF_LOCAL, LOCATION(s)) {
			return false
		}
		if s.Args.Defaults != nil {
			for _, e := range s.Args.Defaults {
				if !symtable_visit_expr(st, e) {
					return false
				}
			}
		}
		if s.Args.KwDefaults != nil {
			for _, e := range s.Args.KwDefaults {
				if e == nil {
					continue
				}
				if !symtable_visit_expr(st, e) {
					return false
				}
			}
		}
		if s.DecoratorList != nil {
			for _, e := range s.DecoratorList {
				if !symtable_visit_expr(st, e) {
					return false
				}
			}
		}
		if len(s.TypeParams) > 0 {
			if !symtable_enter_type_param_block(
				st, s.Name,
				TypeParamsSeqKey(s),
				s.Args.Defaults != nil,
				has_kwonlydefaults(s.Args.Kwonlyargs, s.Args.KwDefaults),
				s.NodeKind(),
				LOCATION(s)) {
				return false
			}
			for _, tp := range s.TypeParams {
				if !symtable_visit_type_param(st, tp) {
					return false
				}
			}
		}
		newSte := ste_new(st, s.Name, FunctionBlock, s, LOCATION(s))

		if _PyAST_GetDocString(s.Body) {
			newSte.SteHasDocstring = true
		}

		if !symtable_visit_annotations(st, s, s.Args, s.Returns, newSte) {
			return false
		}
		if !symtable_enter_existing_block(st, newSte, true) {
			return false
		}
		if !symtable_visit_arguments(st, s.Args) {
			return false
		}
		for _, x := range s.Body {
			if !symtable_visit_stmt(st, x) {
				return false
			}
		}
		if !symtable_exit_block(st) {
			return false
		}
		if len(s.TypeParams) > 0 {
			if !symtable_exit_block(st) {
				return false
			}
		}

	case *ast.ClassDef:
		if !symtable_add_def(st, s.Name, DEF_LOCAL, LOCATION(s)) {
			return false
		}
		if s.DecoratorList != nil {
			for _, e := range s.DecoratorList {
				if !symtable_visit_expr(st, e) {
					return false
				}
			}
		}
		tmp := st.StPrivate
		if len(s.TypeParams) > 0 {
			if !symtable_enter_type_param_block(st, s.Name,
				TypeParamsSeqKey(s),
				false, false, s.NodeKind(),
				LOCATION(s)) {
				return false
			}
			st.StPrivate = s.Name
			st.StCur.SteMangledNames = newPySet()
			for _, tp := range s.TypeParams {
				if !symtable_visit_type_param(st, tp) {
					return false
				}
			}
		}
		for _, e := range s.Bases {
			if !symtable_visit_expr(st, e) {
				return false
			}
		}
		if !check_keywords(st, s.Keywords) {
			return false
		}
		for _, k := range s.Keywords {
			if !symtable_visit_keyword(st, k) {
				return false
			}
		}
		if !symtable_enter_block(st, s.Name, ClassBlock, s, LOCATION(s)) {
			return false
		}
		st.StPrivate = s.Name
		if len(s.TypeParams) > 0 {
			if !symtable_add_def(st, "__type_params__", DEF_LOCAL, LOCATION(s)) {
				return false
			}
			if !symtable_add_def(st, ".type_params", USE, LOCATION(s)) {
				return false
			}
		}

		if _PyAST_GetDocString(s.Body) {
			st.StCur.SteHasDocstring = true
		}

		for _, x := range s.Body {
			if !symtable_visit_stmt(st, x) {
				return false
			}
		}
		if !symtable_exit_block(st) {
			return false
		}
		if len(s.TypeParams) > 0 {
			if !symtable_exit_block(st) {
				return false
			}
		}
		st.StPrivate = tmp

	case *ast.TypeAlias:
		if !symtable_visit_expr(st, s.Name) {
			return false
		}
		nameNode := s.Name.(*ast.Name)
		name := nameNode.Id
		isInClass := st.StCur.SteType == ClassBlock
		isGeneric := len(s.TypeParams) > 0
		if isGeneric {
			if !symtable_enter_type_param_block(
				st, name,
				TypeParamsSeqKey(s),
				false, false, s.NodeKind(),
				LOCATION(s)) {
				return false
			}
			for _, tp := range s.TypeParams {
				if !symtable_visit_type_param(st, tp) {
					return false
				}
			}
		}
		if !symtable_enter_block(st, name, TypeAliasBlock, s, LOCATION(s)) {
			return false
		}
		st.StCur.SteCanSeeClassScope = isInClass
		if isInClass && !symtable_add_def(st, "__classdict__", USE, LOCATION(s.Value)) {
			return false
		}
		if !symtable_visit_expr(st, s.Value) {
			return false
		}
		if !symtable_exit_block(st) {
			return false
		}
		if isGeneric {
			if !symtable_exit_block(st) {
				return false
			}
		}

	case *ast.Return:
		if s.Value != nil {
			if !symtable_visit_expr(st, s.Value) {
				return false
			}
			st.StCur.SteReturnsValue = true
		}
	case *ast.Delete:
		for _, e := range s.Targets {
			if !symtable_visit_expr(st, e) {
				return false
			}
		}
	case *ast.Assign:
		for _, e := range s.Targets {
			if !symtable_visit_expr(st, e) {
				return false
			}
		}
		if !symtable_visit_expr(st, s.Value) {
			return false
		}
	case *ast.AnnAssign:
		st.StCur.SteAnnotationsUsed = true
		if eName, ok := s.Target.(*ast.Name); ok {
			cur := symtable_lookup(st, eName.Id)
			if cur&(DEF_GLOBAL|DEF_NONLOCAL) != 0 &&
				st.StCur.SteSymbols != st.StGlobal &&
				s.Simple != 0 {
				msg := GLOBAL_ANNOT
				if cur&DEF_NONLOCAL != 0 {
					msg = NONLOCAL_ANNOT
				}
				return st.raiseSyntax(fmt.Sprintf(msg, eName.Id), LOCATION(s))
			}
			if s.Simple != 0 {
				if !symtable_add_def(st, eName.Id, DEF_ANNOT|DEF_LOCAL, LOCATION(eName)) {
					return false
				}
			} else if s.Value != nil {
				if !symtable_add_def(st, eName.Id, DEF_LOCAL, LOCATION(eName)) {
					return false
				}
			}
		} else {
			if !symtable_visit_expr(st, s.Target) {
				return false
			}
		}
		if !symtable_visit_annotation(st, s.Annotation, st.StCur.SteId+1) {
			return false
		}
		if s.Value != nil {
			if !symtable_visit_expr(st, s.Value) {
				return false
			}
		}
	case *ast.AugAssign:
		if !symtable_visit_expr(st, s.Target) {
			return false
		}
		if !symtable_visit_expr(st, s.Value) {
			return false
		}
	case *ast.For:
		if !symtable_visit_expr(st, s.Target) {
			return false
		}
		if !symtable_visit_expr(st, s.Iter) {
			return false
		}
		old := enter_conditional_block(st)
		for _, x := range s.Body {
			if !symtable_visit_stmt(st, x) {
				return false
			}
		}
		if s.Orelse != nil {
			for _, x := range s.Orelse {
				if !symtable_visit_stmt(st, x) {
					return false
				}
			}
		}
		leave_conditional_block(st, old)
	case *ast.While:
		if !symtable_visit_expr(st, s.Test) {
			return false
		}
		old := enter_conditional_block(st)
		for _, x := range s.Body {
			if !symtable_visit_stmt(st, x) {
				return false
			}
		}
		if s.Orelse != nil {
			for _, x := range s.Orelse {
				if !symtable_visit_stmt(st, x) {
					return false
				}
			}
		}
		leave_conditional_block(st, old)
	case *ast.If:
		/* XXX if 0: and lookup_yield() hacks */
		if !symtable_visit_expr(st, s.Test) {
			return false
		}
		old := enter_conditional_block(st)
		for _, x := range s.Body {
			if !symtable_visit_stmt(st, x) {
				return false
			}
		}
		if s.Orelse != nil {
			for _, x := range s.Orelse {
				if !symtable_visit_stmt(st, x) {
					return false
				}
			}
		}
		leave_conditional_block(st, old)
	case *ast.Match:
		if !symtable_visit_expr(st, s.Subject) {
			return false
		}
		old := enter_conditional_block(st)
		for _, x := range s.Cases {
			if !symtable_visit_match_case(st, x) {
				return false
			}
		}
		leave_conditional_block(st, old)
	case *ast.Raise:
		if s.Exc != nil {
			if !symtable_visit_expr(st, s.Exc) {
				return false
			}
			if s.Cause != nil {
				if !symtable_visit_expr(st, s.Cause) {
					return false
				}
			}
		}
	case *ast.Try:
		old := enter_conditional_block(st)
		oldTry := enter_try_block(st)
		for _, x := range s.Body {
			if !symtable_visit_stmt(st, x) {
				return false
			}
		}
		for _, x := range s.Handlers {
			if !symtable_visit_excepthandler(st, x) {
				return false
			}
		}
		for _, x := range s.Orelse {
			if !symtable_visit_stmt(st, x) {
				return false
			}
		}
		for _, x := range s.Finalbody {
			if !symtable_visit_stmt(st, x) {
				return false
			}
		}
		leave_try_block(st, oldTry)
		leave_conditional_block(st, old)
	case *ast.TryStar:
		old := enter_conditional_block(st)
		oldTry := enter_try_block(st)
		for _, x := range s.Body {
			if !symtable_visit_stmt(st, x) {
				return false
			}
		}
		for _, x := range s.Handlers {
			if !symtable_visit_excepthandler(st, x) {
				return false
			}
		}
		for _, x := range s.Orelse {
			if !symtable_visit_stmt(st, x) {
				return false
			}
		}
		for _, x := range s.Finalbody {
			if !symtable_visit_stmt(st, x) {
				return false
			}
		}
		leave_try_block(st, oldTry)
		leave_conditional_block(st, old)
	case *ast.Assert:
		if !symtable_visit_expr(st, s.Test) {
			return false
		}
		if s.Msg != nil {
			if !symtable_visit_expr(st, s.Msg) {
				return false
			}
		}
	case *ast.Import:
		if s.IsLazy != 0 && !check_lazy_import_context(st, s, "import") {
			return false
		}
		for _, a := range s.Names {
			if !symtable_visit_alias(st, a) {
				return false
			}
		}
	case *ast.ImportFrom:
		if s.IsLazy != 0 {
			if !check_lazy_import_context(st, s, "from ... import") {
				return false
			}
			for _, a := range s.Names {
				if a.Name == "*" {
					return st.raiseSyntax("lazy from ... import * is not allowed", LOCATION(s))
				}
			}
		}
		for _, a := range s.Names {
			if !symtable_visit_alias(st, a) {
				return false
			}
		}
		if !check_import_from(st, s) {
			return false
		}
	case *ast.Global:
		for _, name := range s.Names {
			cur := symtable_lookup(st, name)
			if cur&(DEF_PARAM|DEF_LOCAL|USE|DEF_ANNOT) != 0 {
				var msg string
				if cur&DEF_PARAM != 0 {
					msg = GLOBAL_PARAM
				} else if cur&USE != 0 {
					msg = GLOBAL_AFTER_USE
				} else if cur&DEF_ANNOT != 0 {
					msg = GLOBAL_ANNOT
				} else { /* DEF_LOCAL */
					msg = GLOBAL_AFTER_ASSIGN
				}
				return st.raiseSyntax(fmt.Sprintf(msg, name), LOCATION(s))
			}
			if !symtable_add_def(st, name, DEF_GLOBAL, LOCATION(s)) {
				return false
			}
			if !symtable_record_directive(st, name, LOCATION(s)) {
				return false
			}
		}
	case *ast.Nonlocal:
		for _, name := range s.Names {
			cur := symtable_lookup(st, name)
			if cur&(DEF_PARAM|DEF_LOCAL|USE|DEF_ANNOT) != 0 {
				var msg string
				if cur&DEF_PARAM != 0 {
					msg = NONLOCAL_PARAM
				} else if cur&USE != 0 {
					msg = NONLOCAL_AFTER_USE
				} else if cur&DEF_ANNOT != 0 {
					msg = NONLOCAL_ANNOT
				} else { /* DEF_LOCAL */
					msg = NONLOCAL_AFTER_ASSIGN
				}
				return st.raiseSyntax(fmt.Sprintf(msg, name), LOCATION(s))
			}
			if !symtable_add_def(st, name, DEF_NONLOCAL, LOCATION(s)) {
				return false
			}
			if !symtable_record_directive(st, name, LOCATION(s)) {
				return false
			}
		}
	case *ast.Expr:
		if !symtable_visit_expr(st, s.Value) {
			return false
		}
	case *ast.Pass, *ast.Break, *ast.Continue:
		/* nothing to do here */
	case *ast.With:
		old := enter_conditional_block(st)
		for _, item := range s.Items {
			if !symtable_visit_withitem(st, item) {
				return false
			}
		}
		for _, x := range s.Body {
			if !symtable_visit_stmt(st, x) {
				return false
			}
		}
		leave_conditional_block(st, old)
	case *ast.AsyncFunctionDef:
		if !symtable_add_def(st, s.Name, DEF_LOCAL, LOCATION(s)) {
			return false
		}
		if s.Args.Defaults != nil {
			for _, e := range s.Args.Defaults {
				if !symtable_visit_expr(st, e) {
					return false
				}
			}
		}
		if s.Args.KwDefaults != nil {
			for _, e := range s.Args.KwDefaults {
				if e == nil {
					continue
				}
				if !symtable_visit_expr(st, e) {
					return false
				}
			}
		}
		if s.DecoratorList != nil {
			for _, e := range s.DecoratorList {
				if !symtable_visit_expr(st, e) {
					return false
				}
			}
		}
		if len(s.TypeParams) > 0 {
			if !symtable_enter_type_param_block(
				st, s.Name,
				TypeParamsSeqKey(s),
				s.Args.Defaults != nil,
				has_kwonlydefaults(s.Args.Kwonlyargs, s.Args.KwDefaults),
				s.NodeKind(),
				LOCATION(s)) {
				return false
			}
			for _, tp := range s.TypeParams {
				if !symtable_visit_type_param(st, tp) {
					return false
				}
			}
		}
		newSte := ste_new(st, s.Name, FunctionBlock, s, LOCATION(s))

		if _PyAST_GetDocString(s.Body) {
			newSte.SteHasDocstring = true
		}

		if !symtable_visit_annotations(st, s, s.Args, s.Returns, newSte) {
			return false
		}
		if !symtable_enter_existing_block(st, newSte, true) {
			return false
		}

		st.StCur.SteCoroutine = true
		if !symtable_visit_arguments(st, s.Args) {
			return false
		}
		for _, x := range s.Body {
			if !symtable_visit_stmt(st, x) {
				return false
			}
		}
		if !symtable_exit_block(st) {
			return false
		}
		if len(s.TypeParams) > 0 {
			if !symtable_exit_block(st) {
				return false
			}
		}
	case *ast.AsyncWith:
		maybe_set_ste_coroutine_for_module(st, s)
		if !symtable_raise_if_not_coroutine(st, ASYNC_WITH_OUTSIDE_ASYNC_FUNC, LOCATION(s)) {
			return false
		}
		old := enter_conditional_block(st)
		for _, item := range s.Items {
			if !symtable_visit_withitem(st, item) {
				return false
			}
		}
		for _, x := range s.Body {
			if !symtable_visit_stmt(st, x) {
				return false
			}
		}
		leave_conditional_block(st, old)
	case *ast.AsyncFor:
		maybe_set_ste_coroutine_for_module(st, s)
		if !symtable_raise_if_not_coroutine(st, ASYNC_FOR_OUTSIDE_ASYNC_FUNC, LOCATION(s)) {
			return false
		}
		if !symtable_visit_expr(st, s.Target) {
			return false
		}
		if !symtable_visit_expr(st, s.Iter) {
			return false
		}
		old := enter_conditional_block(st)
		for _, x := range s.Body {
			if !symtable_visit_stmt(st, x) {
				return false
			}
		}
		if s.Orelse != nil {
			for _, x := range s.Orelse {
				if !symtable_visit_stmt(st, x) {
					return false
				}
			}
		}
		leave_conditional_block(st, old)
	}
	return true
}

func symtable_extend_namedexpr_scope(st *Symtable, e *ast.Name) bool {
	targetName := e.Id

	/* Iterate over the stack in reverse and add to the nearest adequate scope */
	for i := len(st.StStack) - 1; i >= 0; i-- {
		ste := st.StStack[i]

		/* If we find a comprehension scope, check for a target binding conflict
		 * with iteration variables, otherwise skip it. */
		if ste.SteComprehension != NoComprehension {
			targetInScope := symtable_lookup_entry(st, ste, targetName)
			if targetInScope&DEF_COMP_ITER != 0 && targetInScope&DEF_LOCAL != 0 {
				return st.raiseSyntax(fmt.Sprintf(NAMED_EXPR_COMP_CONFLICT, targetName), LOCATION(e))
			}
			continue
		}

		/* If we find a FunctionBlock entry, add as GLOBAL/LOCAL or NONLOCAL/LOCAL */
		if ste.SteType == FunctionBlock {
			targetInScope := symtable_lookup_entry(st, ste, targetName)
			if targetInScope&DEF_GLOBAL != 0 {
				if !symtable_add_def(st, targetName, DEF_GLOBAL, LOCATION(e)) {
					return false
				}
			} else {
				if !symtable_add_def(st, targetName, DEF_NONLOCAL, LOCATION(e)) {
					return false
				}
			}
			if !symtable_record_directive(st, targetName, LOCATION(e)) {
				return false
			}

			return symtable_add_def_helper(st, targetName, DEF_LOCAL, ste, LOCATION(e))
		}
		/* If we find a ModuleBlock entry, add as GLOBAL */
		if ste.SteType == ModuleBlock {
			if !symtable_add_def(st, targetName, DEF_GLOBAL, LOCATION(e)) {
				return false
			}
			if !symtable_record_directive(st, targetName, LOCATION(e)) {
				return false
			}

			return symtable_add_def_helper(st, targetName, DEF_GLOBAL, ste, LOCATION(e))
		}
		/* Disallow usage in ClassBlock and type scopes */
		if ste.SteType == ClassBlock ||
			ste.SteType == TypeParametersBlock ||
			ste.SteType == TypeAliasBlock ||
			ste.SteType == TypeVariableBlock {
			var msg string
			switch ste.SteType {
			case ClassBlock:
				msg = NAMED_EXPR_COMP_IN_CLASS
			case TypeParametersBlock:
				msg = NAMED_EXPR_COMP_IN_TYPEPARAM
			case TypeAliasBlock:
				msg = NAMED_EXPR_COMP_IN_TYPEALIAS
			case TypeVariableBlock:
				msg = NAMED_EXPR_COMP_IN_TYPEVAR_BOUND
			}
			return st.raiseSyntax(msg, LOCATION(e))
		}
	}

	/* We should always find either a function-like block, ModuleBlock or
	   ClassBlock and should never fall to this case. */
	return st.raiseSystem("unreachable named-expression scope")
}

func symtable_handle_namedexpr(st *Symtable, e *ast.NamedExpr) bool {
	if st.StCur.SteCompIterExpr > 0 {
		/* Assignment isn't allowed in a comprehension iterable expression */
		return st.raiseSyntax(NAMED_EXPR_COMP_ITER_EXPR, LOCATION(e))
	}
	if st.StCur.SteComprehension != NoComprehension {
		/* Inside a comprehension body, so find the right target scope */
		target, ok := e.Target.(*ast.Name)
		if !ok {
			return st.raiseSystem("named expression target is not a Name")
		}
		if !symtable_extend_namedexpr_scope(st, target) {
			return false
		}
	}
	if !symtable_visit_expr(st, e.Value) {
		return false
	}
	if !symtable_visit_expr(st, e.Target) {
		return false
	}
	return true
}

func symtable_visit_expr(st *Symtable, e ast.ExprTy) bool {
	if !st.enterRecursive() {
		return false
	}
	defer st.leaveRecursive()
	switch e := e.(type) {
	case *ast.NamedExpr:
		if !symtable_raise_if_annotation_block(st, "named expression", e) {
			return false
		}
		if !symtable_handle_namedexpr(st, e) {
			return false
		}
	case *ast.BoolOp:
		for _, x := range e.Values {
			if !symtable_visit_expr(st, x) {
				return false
			}
		}
	case *ast.BinOp:
		if !symtable_visit_expr(st, e.Left) {
			return false
		}
		if !symtable_visit_expr(st, e.Right) {
			return false
		}
	case *ast.UnaryOp:
		if !symtable_visit_expr(st, e.Operand) {
			return false
		}
	case *ast.Lambda:
		if e.Args.Defaults != nil {
			for _, x := range e.Args.Defaults {
				if !symtable_visit_expr(st, x) {
					return false
				}
			}
		}
		if e.Args.KwDefaults != nil {
			for _, x := range e.Args.KwDefaults {
				if x == nil {
					continue
				}
				if !symtable_visit_expr(st, x) {
					return false
				}
			}
		}
		if !symtable_enter_block(st, "<lambda>", FunctionBlock, e, LOCATION(e)) {
			return false
		}
		if !symtable_visit_arguments(st, e.Args) {
			return false
		}
		if !symtable_visit_expr(st, e.Body) {
			return false
		}
		if !symtable_exit_block(st) {
			return false
		}
	case *ast.IfExp:
		if !symtable_visit_expr(st, e.Test) {
			return false
		}
		if !symtable_visit_expr(st, e.Body) {
			return false
		}
		if !symtable_visit_expr(st, e.Orelse) {
			return false
		}
	case *ast.Dict:
		for _, x := range e.Keys {
			if x == nil {
				continue
			}
			if !symtable_visit_expr(st, x) {
				return false
			}
		}
		for _, x := range e.Values {
			if !symtable_visit_expr(st, x) {
				return false
			}
		}
	case *ast.Set:
		for _, x := range e.Elts {
			if !symtable_visit_expr(st, x) {
				return false
			}
		}
	case *ast.GeneratorExp:
		if !symtable_visit_genexp(st, e) {
			return false
		}
	case *ast.ListComp:
		if !symtable_visit_listcomp(st, e) {
			return false
		}
	case *ast.SetComp:
		if !symtable_visit_setcomp(st, e) {
			return false
		}
	case *ast.DictComp:
		if !symtable_visit_dictcomp(st, e) {
			return false
		}
	case *ast.Yield:
		if !symtable_raise_if_annotation_block(st, "yield expression", e) {
			return false
		}
		if e.Value != nil {
			if !symtable_visit_expr(st, e.Value) {
				return false
			}
		}
		st.StCur.SteGenerator = true
		if st.StCur.SteComprehension != NoComprehension {
			return symtable_raise_if_comprehension_block(st, e)
		}
	case *ast.YieldFrom:
		if !symtable_raise_if_annotation_block(st, "yield expression", e) {
			return false
		}
		if !symtable_visit_expr(st, e.Value) {
			return false
		}
		st.StCur.SteGenerator = true
		if st.StCur.SteComprehension != NoComprehension {
			return symtable_raise_if_comprehension_block(st, e)
		}
	case *ast.Await:
		if !symtable_raise_if_annotation_block(st, "await expression", e) {
			return false
		}
		if !allows_top_level_await(st) {
			if !_PyST_IsFunctionLike(st.StCur) {
				return st.raiseSyntax("'await' outside function", LOCATION(e))
			}
			if !IS_ASYNC_DEF(st) && st.StCur.SteComprehension == NoComprehension {
				return st.raiseSyntax("'await' outside async function", LOCATION(e))
			}
		}
		if !symtable_visit_expr(st, e.Value) {
			return false
		}
		st.StCur.SteCoroutine = true
	case *ast.Compare:
		if !symtable_visit_expr(st, e.Left) {
			return false
		}
		for _, x := range e.Comparators {
			if !symtable_visit_expr(st, x) {
				return false
			}
		}
	case *ast.Call:
		if !symtable_visit_expr(st, e.Func) {
			return false
		}
		for _, x := range e.Args {
			if !symtable_visit_expr(st, x) {
				return false
			}
		}
		if !check_keywords(st, e.Keywords) {
			return false
		}
		for _, x := range e.Keywords {
			if x == nil {
				continue
			}
			if !symtable_visit_keyword(st, x) {
				return false
			}
		}
	case *ast.FormattedValue:
		if !symtable_visit_expr(st, e.Value) {
			return false
		}
		if e.FormatSpec != nil {
			if !symtable_visit_expr(st, e.FormatSpec) {
				return false
			}
		}
	case *ast.Interpolation:
		if !symtable_visit_expr(st, e.Value) {
			return false
		}
		if e.FormatSpec != nil {
			if !symtable_visit_expr(st, e.FormatSpec) {
				return false
			}
		}
	case *ast.JoinedStr:
		for _, x := range e.Values {
			if !symtable_visit_expr(st, x) {
				return false
			}
		}
	case *ast.TemplateStr:
		for _, x := range e.Values {
			if !symtable_visit_expr(st, x) {
				return false
			}
		}
	case *ast.Constant:
		/* Nothing to do here. */
	case *ast.Attribute:
		/* The following exprs can be assignment targets. */
		if !check_name(st, e.Attr, LOCATION(e), e.Ctx) {
			return false
		}
		if !symtable_visit_expr(st, e.Value) {
			return false
		}
	case *ast.Subscript:
		if !symtable_visit_expr(st, e.Value) {
			return false
		}
		if !symtable_visit_expr(st, e.Slice) {
			return false
		}
	case *ast.Starred:
		if !symtable_visit_expr(st, e.Value) {
			return false
		}
	case *ast.Slice:
		if e.Lower != nil {
			if !symtable_visit_expr(st, e.Lower) {
				return false
			}
		}
		if e.Upper != nil {
			if !symtable_visit_expr(st, e.Upper) {
				return false
			}
		}
		if e.Step != nil {
			if !symtable_visit_expr(st, e.Step) {
				return false
			}
		}
	case *ast.Name:
		if !st.StCur.SteInUnevaluatedAnnotation {
			flag := DEF_LOCAL
			if e.Ctx == ast.Load {
				flag = USE
			}
			if !symtable_add_def_ctx(st, e.Id, flag, LOCATION(e), e.Ctx) {
				return false
			}
			/* Special-case super: it counts as a use of __class__ */
			if e.Ctx == ast.Load && _PyST_IsFunctionLike(st.StCur) && e.Id == "super" {
				if !symtable_add_def(st, "__class__", USE, LOCATION(e)) {
					return false
				}
			}
		}
	case *ast.List:
		/* child nodes of List and Tuple will have expr_context set */
		for _, x := range e.Elts {
			if !symtable_visit_expr(st, x) {
				return false
			}
		}
	case *ast.Tuple:
		for _, x := range e.Elts {
			if !symtable_visit_expr(st, x) {
				return false
			}
		}
	}
	return true
}

func symtable_visit_type_param_bound_or_default(st *Symtable, e ast.ExprTy, name string,
	tp ast.TypeParamTy, key any, steScopeInfo string) bool {
	if name == "__classdict__" {
		return st.raiseSyntax(fmt.Sprintf("reserved name '%s' cannot be used for type parameter", name), LOCATION(tp))
	}

	if e != nil {
		isInClass := st.StCur.SteCanSeeClassScope
		if !symtable_enter_block(st, name, TypeVariableBlock, key, LOCATION(e)) {
			return false
		}

		st.StCur.SteCanSeeClassScope = isInClass
		if isInClass && !symtable_add_def(st, "__classdict__", USE, LOCATION(e)) {
			return false
		}

		st.StCur.SteScopeInfo = steScopeInfo
		if !symtable_visit_expr(st, e) {
			return false
		}

		if !symtable_exit_block(st) {
			return false
		}
	}
	return true
}

func symtable_visit_type_param(st *Symtable, tp ast.TypeParamTy) bool {
	if !st.enterRecursive() {
		return false
	}
	defer st.leaveRecursive()
	switch tp := tp.(type) {
	case *ast.TypeVar:
		if !symtable_add_def(st, tp.Name, DEF_TYPE_PARAM|DEF_LOCAL, LOCATION(tp)) {
			return false
		}

		steScopeInfo := ""
		bound := tp.Bound
		if bound != nil {
			if bound.NodeKind() == ast.Tuple_kind {
				steScopeInfo = "a TypeVar constraint"
			} else {
				steScopeInfo = "a TypeVar bound"
			}
		}

		// We must use a different key for the bound and default.
		if !symtable_visit_type_param_bound_or_default(st, tp.Bound, tp.Name,
			tp, tp, steScopeInfo) {
			return false
		}

		defaultKey := st.keyID(tp) + 1
		if !symtable_visit_type_param_bound_or_default(st, tp.DefaultValue, tp.Name,
			tp, defaultKey, "a TypeVar default") {
			return false
		}
	case *ast.TypeVarTuple:
		if !symtable_add_def(st, tp.Name, DEF_TYPE_PARAM|DEF_LOCAL, LOCATION(tp)) {
			return false
		}

		if !symtable_visit_type_param_bound_or_default(st, tp.DefaultValue, tp.Name,
			tp, tp, "a TypeVarTuple default") {
			return false
		}
	case *ast.ParamSpec:
		if !symtable_add_def(st, tp.Name, DEF_TYPE_PARAM|DEF_LOCAL, LOCATION(tp)) {
			return false
		}

		if !symtable_visit_type_param_bound_or_default(st, tp.DefaultValue, tp.Name,
			tp, tp, "a ParamSpec default") {
			return false
		}
	}
	return true
}

func symtable_visit_pattern(st *Symtable, p ast.PatternTy) bool {
	if !st.enterRecursive() {
		return false
	}
	defer st.leaveRecursive()
	switch p := p.(type) {
	case *ast.MatchValue:
		if !symtable_visit_expr(st, p.Value) {
			return false
		}
	case *ast.MatchSingleton:
		/* Nothing to do here. */
	case *ast.MatchSequence:
		for _, x := range p.Patterns {
			if !symtable_visit_pattern(st, x) {
				return false
			}
		}
	case *ast.MatchStar:
		if p.Name != "" {
			if !symtable_add_def(st, p.Name, DEF_LOCAL, LOCATION(p)) {
				return false
			}
		}
	case *ast.MatchMapping:
		for _, x := range p.Keys {
			if !symtable_visit_expr(st, x) {
				return false
			}
		}
		for _, x := range p.Patterns {
			if !symtable_visit_pattern(st, x) {
				return false
			}
		}
		if p.Rest != "" {
			if !symtable_add_def(st, p.Rest, DEF_LOCAL, LOCATION(p)) {
				return false
			}
		}
	case *ast.MatchClass:
		if !symtable_visit_expr(st, p.Cls) {
			return false
		}
		for _, x := range p.Patterns {
			if !symtable_visit_pattern(st, x) {
				return false
			}
		}
		if !check_kwd_patterns(st, p) {
			return false
		}
		for _, x := range p.KwdPatterns {
			if !symtable_visit_pattern(st, x) {
				return false
			}
		}
	case *ast.MatchAs:
		if p.Pattern != nil {
			if !symtable_visit_pattern(st, p.Pattern) {
				return false
			}
		}
		if p.Name != "" {
			if !symtable_add_def(st, p.Name, DEF_LOCAL, LOCATION(p)) {
				return false
			}
		}
	case *ast.MatchOr:
		for _, x := range p.Patterns {
			if !symtable_visit_pattern(st, x) {
				return false
			}
		}
	}
	return true
}

func symtable_implicit_arg(st *Symtable, pos int) bool {
	id := fmt.Sprintf(".%d", pos)
	return symtable_add_def(st, id, DEF_PARAM, st.StCur.SteLoc)
}

func symtable_visit_params(st *Symtable, args []ast.ArgTy) bool {
	for _, arg := range args {
		if !symtable_add_def(st, arg.Arg, DEF_PARAM, LOCATION(arg)) {
			return false
		}
	}
	return true
}

func symtable_visit_annotation(st *Symtable, annotation ast.ExprTy, key any) bool {
	// Annotations in local scopes are not executed and should not affect the symtable
	isUnevaluated := st.StCur.SteType == FunctionBlock

	// Module-level annotations are always considered conditional because the module
	// may be partially executed.
	if (st.StCur.SteType == ClassBlock && st.StCur.SteInConditionalBlock ||
		st.StCur.SteType == ModuleBlock) &&
		!st.StCur.SteHasConditionalAnnotations {
		st.StCur.SteHasConditionalAnnotations = true
		if !symtable_add_def(st, "__conditional_annotations__", USE, LOCATION(annotation)) {
			return false
		}
	}
	parentSte := st.StCur
	if parentSte.SteAnnotationBlock == nil {
		currentType := parentSte.SteType
		if !symtable_enter_block(st, "__annotate__", AnnotationBlock, key, LOCATION(annotation)) {
			return false
		}
		parentSte.SteAnnotationBlock = st.StCur
		futureAnnotations := st.StFuture.FfFeatures & CO_FUTURE_ANNOTATIONS
		if currentType == ClassBlock && futureAnnotations == 0 {
			st.StCur.SteCanSeeClassScope = true
			parentSte.SteNeedsClassdict = true
			if !symtable_add_def(st, "__classdict__", USE, LOCATION(annotation)) {
				return false
			}
		}
	} else {
		if !symtable_enter_existing_block(st, parentSte.SteAnnotationBlock, false) {
			return false
		}
	}
	if isUnevaluated {
		st.StCur.SteInUnevaluatedAnnotation = true
	}
	rc := symtable_visit_expr(st, annotation)
	if isUnevaluated {
		st.StCur.SteInUnevaluatedAnnotation = false
	}
	if !symtable_exit_block(st) {
		return false
	}
	return rc
}

func symtable_visit_argannotations(st *Symtable, args []ast.ArgTy) bool {
	for _, arg := range args {
		if arg.Annotation != nil {
			st.StCur.SteAnnotationsUsed = true
			if !symtable_visit_expr(st, arg.Annotation) {
				return false
			}
		}
	}
	return true
}

func symtable_visit_annotations(st *Symtable, o ast.StmtTy, a ast.ArgumentsTy, returns ast.ExprTy,
	functionSte *PySTEntryObject) bool {
	isInClass := st.StCur.SteCanSeeClassScope
	currentType := st.StCur.SteType
	if !symtable_enter_block(st, "__annotate__", AnnotationBlock, a, LOCATION(o)) {
		return false
	}
	st.StCur.SteFunctionName = functionSte.SteName
	if isInClass || currentType == ClassBlock {
		st.StCur.SteCanSeeClassScope = true
		if !symtable_add_def(st, "__classdict__", USE, LOCATION(o)) {
			return false
		}
	}
	if a.Posonlyargs != nil && !symtable_visit_argannotations(st, a.Posonlyargs) {
		return false
	}
	if a.Args != nil && !symtable_visit_argannotations(st, a.Args) {
		return false
	}
	if a.Vararg != nil && a.Vararg.Annotation != nil {
		st.StCur.SteAnnotationsUsed = true
		if !symtable_visit_expr(st, a.Vararg.Annotation) {
			return false
		}
	}
	if a.Kwarg != nil && a.Kwarg.Annotation != nil {
		st.StCur.SteAnnotationsUsed = true
		if !symtable_visit_expr(st, a.Kwarg.Annotation) {
			return false
		}
	}
	if a.Kwonlyargs != nil && !symtable_visit_argannotations(st, a.Kwonlyargs) {
		return false
	}
	if returns != nil {
		st.StCur.SteAnnotationsUsed = true
		if !symtable_visit_expr(st, returns) {
			return false
		}
	}
	if !symtable_exit_block(st) {
		return false
	}
	return true
}

func symtable_visit_arguments(st *Symtable, a ast.ArgumentsTy) bool {
	/* skip default arguments inside function block
	   XXX should ast be different? */
	if a.Posonlyargs != nil && !symtable_visit_params(st, a.Posonlyargs) {
		return false
	}
	if a.Args != nil && !symtable_visit_params(st, a.Args) {
		return false
	}
	if a.Kwonlyargs != nil && !symtable_visit_params(st, a.Kwonlyargs) {
		return false
	}
	if a.Vararg != nil {
		if !symtable_add_def(st, a.Vararg.Arg, DEF_PARAM, LOCATION(a.Vararg)) {
			return false
		}
		st.StCur.SteVarargs = true
	}
	if a.Kwarg != nil {
		if !symtable_add_def(st, a.Kwarg.Arg, DEF_PARAM, LOCATION(a.Kwarg)) {
			return false
		}
		st.StCur.SteVarkeywords = true
	}
	return true
}

func symtable_visit_excepthandler(st *Symtable, eh ast.ExcepthandlerTy) bool {
	h := eh.(*ast.ExceptHandler)
	if h.Type != nil {
		if !symtable_visit_expr(st, h.Type) {
			return false
		}
	}
	if h.Name != "" {
		if !symtable_add_def(st, h.Name, DEF_LOCAL, LOCATION(h)) {
			return false
		}
	}
	for _, x := range h.Body {
		if !symtable_visit_stmt(st, x) {
			return false
		}
	}
	return true
}

func symtable_visit_withitem(st *Symtable, item ast.WithitemTy) bool {
	if !symtable_visit_expr(st, item.ContextExpr) {
		return false
	}
	if item.OptionalVars != nil {
		if !symtable_visit_expr(st, item.OptionalVars) {
			return false
		}
	}
	return true
}

func symtable_visit_match_case(st *Symtable, m ast.MatchCaseTy) bool {
	if !symtable_visit_pattern(st, m.Pattern) {
		return false
	}
	if m.Guard != nil {
		if !symtable_visit_expr(st, m.Guard) {
			return false
		}
	}
	for _, x := range m.Body {
		if !symtable_visit_stmt(st, x) {
			return false
		}
	}
	return true
}

func symtable_visit_alias(st *Symtable, a ast.AliasTy) bool {
	/* Compute store_name, the name actually bound by the import operation. It
	   is different than a->name when a->name is a dotted package name. */
	name := a.Name
	if a.Asname != "" {
		name = a.Asname
	}
	storeName := name
	if dot := strings.IndexByte(name, '.'); dot >= 0 {
		storeName = name[:dot]
	}
	if name != "*" {
		return symtable_add_def(st, storeName, DEF_IMPORT, LOCATION(a))
	}
	if st.StCur.SteType != ModuleBlock {
		return st.raiseSyntax(IMPORT_STAR_WARNING, LOCATION(a))
	}
	return true
}

func symtable_visit_comprehension(st *Symtable, lc ast.ComprehensionTy) bool {
	st.StCur.SteCompIterTarget = true
	if !symtable_visit_expr(st, lc.Target) {
		return false
	}
	st.StCur.SteCompIterTarget = false
	st.StCur.SteCompIterExpr++
	if !symtable_visit_expr(st, lc.Iter) {
		return false
	}
	st.StCur.SteCompIterExpr--
	for _, x := range lc.Ifs {
		if !symtable_visit_expr(st, x) {
			return false
		}
	}
	if lc.IsAsync != 0 {
		st.StCur.SteCoroutine = true
	}
	return true
}

func symtable_visit_keyword(st *Symtable, k ast.KeywordTy) bool {
	return symtable_visit_expr(st, k.Value)
}

func symtable_handle_comprehension(st *Symtable, e ast.ExprTy,
	scopeName string, generators []ast.ComprehensionTy,
	elt, value ast.ExprTy) bool {
	isGenerator := e.NodeKind() == ast.GeneratorExp_kind
	outermost := generators[0]
	/* Outermost iterator is evaluated in current scope */
	st.StCur.SteCompIterExpr++
	if !symtable_visit_expr(st, outermost.Iter) {
		return false
	}
	st.StCur.SteCompIterExpr--
	/* Create comprehension scope for the rest */
	if scopeName == "" || !symtable_enter_block(st, scopeName, FunctionBlock, e, LOCATION(e)) {
		return false
	}
	switch e.NodeKind() {
	case ast.ListComp_kind:
		st.StCur.SteComprehension = ListComprehension
	case ast.SetComp_kind:
		st.StCur.SteComprehension = SetComprehension
	case ast.DictComp_kind:
		st.StCur.SteComprehension = DictComprehension
	default:
		st.StCur.SteComprehension = GeneratorExpression
	}
	if outermost.IsAsync != 0 {
		st.StCur.SteCoroutine = true
	}

	/* Outermost iter is received as an argument */
	if !symtable_implicit_arg(st, 0) {
		symtable_exit_block(st)
		return false
	}
	/* Visit iteration variable target, and mark them as such */
	st.StCur.SteCompIterTarget = true
	if !symtable_visit_expr(st, outermost.Target) {
		return false
	}
	st.StCur.SteCompIterTarget = false
	/* Visit the rest of the comprehension body */
	for _, x := range outermost.Ifs {
		if !symtable_visit_expr(st, x) {
			return false
		}
	}
	for _, lc := range generators[1:] {
		if !symtable_visit_comprehension(st, lc) {
			return false
		}
	}
	if value != nil {
		if !symtable_visit_expr(st, value) {
			return false
		}
	}
	if !symtable_visit_expr(st, elt) {
		return false
	}
	st.StCur.SteGenerator = isGenerator
	isAsync := st.StCur.SteCoroutine && !isGenerator
	if !symtable_exit_block(st) {
		return false
	}
	if isAsync &&
		!IS_ASYNC_DEF(st) &&
		st.StCur.SteComprehension == NoComprehension &&
		!allows_top_level_await(st) {
		return st.raiseSyntax("asynchronous comprehension outside of an asynchronous function", LOCATION(e))
	}
	if isAsync {
		st.StCur.SteCoroutine = true
	}
	return true
}

func symtable_visit_genexp(st *Symtable, e *ast.GeneratorExp) bool {
	return symtable_handle_comprehension(st, e, "<genexpr>", e.Generators, e.Elt, nil)
}

func symtable_visit_listcomp(st *Symtable, e *ast.ListComp) bool {
	return symtable_handle_comprehension(st, e, "<listcomp>", e.Generators, e.Elt, nil)
}

func symtable_visit_setcomp(st *Symtable, e *ast.SetComp) bool {
	return symtable_handle_comprehension(st, e, "<setcomp>", e.Generators, e.Elt, nil)
}

func symtable_visit_dictcomp(st *Symtable, e *ast.DictComp) bool {
	return symtable_handle_comprehension(st, e, "<dictcomp>", e.Generators, e.Key, e.Value)
}

func symtable_raise_if_annotation_block(st *Symtable, name string, e ast.ExprTy) bool {
	typ := st.StCur.SteType
	var msg string
	if typ == AnnotationBlock {
		msg = fmt.Sprintf(ANNOTATION_NOT_ALLOWED, name)
	} else if typ == TypeVariableBlock {
		info := st.StCur.SteScopeInfo
		msg = fmt.Sprintf(EXPR_NOT_ALLOWED_IN_TYPE_VARIABLE, name, info)
	} else if typ == TypeAliasBlock {
		msg = fmt.Sprintf(EXPR_NOT_ALLOWED_IN_TYPE_ALIAS, name)
	} else if typ == TypeParametersBlock {
		msg = fmt.Sprintf(EXPR_NOT_ALLOWED_IN_TYPE_PARAMETERS, name)
	} else {
		return true
	}

	return st.raiseSyntax(msg, LOCATION(e))
}

func symtable_raise_if_comprehension_block(st *Symtable, e ast.ExprTy) bool {
	typ := st.StCur.SteComprehension
	msg := "'yield' inside generator expression"
	if typ == ListComprehension {
		msg = "'yield' inside list comprehension"
	} else if typ == SetComprehension {
		msg = "'yield' inside set comprehension"
	} else if typ == DictComprehension {
		msg = "'yield' inside dict comprehension"
	}
	return st.raiseSyntax(msg, LOCATION(e))
}

func symtable_raise_if_not_coroutine(st *Symtable, msg string, loc PySourceLocation) bool {
	if !st.StCur.SteCoroutine {
		return st.raiseSyntax(msg, loc)
	}
	return true
}

func _Py_MaybeMangle(privateobj string, ste *PySTEntryObject, name string) string {
	/* Special case for type parameter blocks around generic classes: we want
	 * to mangle type parameter names, but not any other names that appear
	 * within the type parameter scope. */
	if ste.SteMangledNames != nil && !ste.SteMangledNames.Contains(name) {
		return name
	}
	return _Py_Mangle(privateobj, name)
}

// PyMaybeMangle is the exported spelling of _Py_MaybeMangle.
func PyMaybeMangle(privateobj string, ste *PySTEntryObject, name string) string {
	return _Py_MaybeMangle(privateobj, ste, name)
}

// _Py_IsPrivateName reports whether ident is a private name: it begins
// with two underscores and does not end with two underscores.
func _Py_IsPrivateName(ident string) bool {
	runes := []rune(ident)
	if len(runes) < 3 || runes[0] != '_' || runes[1] != '_' {
		return false
	}
	if runes[len(runes)-1] == '_' && runes[len(runes)-2] == '_' {
		return false
	}
	return true
}

// PyIsPrivateName is the exported spelling of _Py_IsPrivateName.
func PyIsPrivateName(ident string) bool { return _Py_IsPrivateName(ident) }

func _Py_Mangle(privateobj, ident string) string {
	/* Name mangling: __private becomes _classname__private. This is
	   independent from how the name is used. */
	if privateobj == "" || len(ident) < 2 || ident[0] != '_' || ident[1] != '_' {
		return ident
	}
	identRunes := []rune(ident)
	privateRunes := []rune(privateobj)
	nlen := len(identRunes)
	plen := len(privateRunes)
	/* Don't mangle __id__ or names with dots. */
	if nlen >= 2 && identRunes[nlen-1] == '_' && identRunes[nlen-2] == '_' ||
		strings.ContainsRune(ident, '.') {
		return ident /* Don't mangle __whatever__ */
	}
	/* Strip leading underscores from class name */
	ipriv := 0
	for ipriv < plen && privateRunes[ipriv] == '_' {
		ipriv++
	}
	if ipriv == plen {
		return ident /* Don't mangle if class is just underscores */
	}
	return "_" + string(privateRunes[ipriv:]) + ident
}

// PyMangle is the exported spelling of _Py_Mangle.
func PyMangle(privateobj, ident string) string {
	return _Py_Mangle(privateobj, ident)
}

// _PySymtable_Free is a no-op: Go's garbage collector owns the table.
func _PySymtable_Free(st *Symtable) {}

// PySymtableFree is the exported spelling of _PySymtable_Free.
func PySymtableFree(st *Symtable) { _PySymtable_Free(st) }

// PySTGetSymbol is the exported spelling of _PyST_GetSymbol.
func PySTGetSymbol(ste *PySTEntryObject, name string) int64 { return _PyST_GetSymbol(ste, name) }

// PySTGetScope is the exported spelling of _PyST_GetScope.
func PySTGetScope(ste *PySTEntryObject, name string) int64 { return _PyST_GetScope(ste, name) }

// PySTIsFunctionLike is the exported spelling of _PyST_IsFunctionLike.
func PySTIsFunctionLike(ste *PySTEntryObject) bool { return _PyST_IsFunctionLike(ste) }

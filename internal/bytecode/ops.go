package bytecode

// The operations. Their comments give the meaning of the operands A, B and C
// with these conventions:
//
//   - An operand is a register unless the comment says otherwise. Registers
//     0 to len(LocalsPlusNames)-1 are the localsplus (fast locals, cells and
//     free variables, as CPython's localsplus: a cell or free variable's
//     register holds the cell object); the temporary registers follow.
//     An operand that may name no register is -1 then.
//   - Consts[x] and Names[x] are the elements of [Code.Consts] and
//     [Code.Names] at the index x.
//   - A jump target is the index of an instruction.
//   - An operation that names a run of registers ("B..B+C-1") takes them in
//     order. Calls take [callable, self-or-NULL, arguments...] in a run, as
//     CPython's stack holds them, so that the arguments with or without
//     self are contiguous.
//   - Reading a register never checks that it is bound; the compiler emits
//     OpCheckFast where CPython emits LOAD_FAST_CHECK.
//   - The CPython instruction that an operation corresponds to is named in
//     brackets; its semantics, error messages included, are that
//     instruction's in Python/bytecodes.c of CPython 3.14.6.
const (
	OpNop Op = iota // do nothing [NOP]

	// Loads and moves.
	OpMove               // A = B, NULL included [LOAD_FAST, STORE_FAST, LOAD_FAST_AND_CLEAR, STORE_FAST_MAYBE_NULL, COPY, SWAP]
	OpLoadConst          // A = Consts[B] [LOAD_CONST]
	OpLoadInt            // A = the int B [LOAD_SMALL_INT]
	OpLoadNone           // A = None
	OpLoadNull           // A = NULL [PUSH_NULL]
	OpLoadCommonConstant // A = the constant B: 0 AssertionError, 1 NotImplementedError, 2 builtins.tuple, 3 builtins.all, 4 builtins.any [LOAD_COMMON_CONSTANT]

	// Fast locals.
	OpCheckFast  // raise UnboundLocalError for the local A when it is NULL [LOAD_FAST_CHECK]
	OpDeleteFast // A = NULL, raising UnboundLocalError when it already is [DELETE_FAST]

	// Cells and free variables. A cell's register holds the cell object.
	OpLoadDeref           // A = the contents of the cell B, raising NameError or UnboundLocalError when it is empty [LOAD_DEREF]
	OpStoreDeref          // the contents of the cell B = A [STORE_DEREF]
	OpDeleteDeref         // empty the cell A, raising when it is empty [DELETE_DEREF]
	OpLoadFromDictOrDeref // A = the mapping B's item named after the cell C, else the contents of C [LOAD_FROM_DICT_OR_DEREF]
	OpMakeCell            // A = a new cell holding A (NULL when A is NULL) [MAKE_CELL]

	// Names in a dict: locals, globals, builtins.
	OpLoadName              // A = the name Names[B] from the locals, the globals or the builtins [LOAD_NAME]
	OpStoreName             // the local Names[B] = A [STORE_NAME]
	OpDeleteName            // delete the local Names[B] [DELETE_NAME]
	OpLoadGlobal            // A = the global or builtin Names[B] [LOAD_GLOBAL]
	OpStoreGlobal           // the global Names[B] = A [STORE_GLOBAL]
	OpDeleteGlobal          // delete the global Names[B] [DELETE_GLOBAL]
	OpLoadFromDictOrGlobals // A = the mapping B's item Names[C], else the global or builtin Names[C] [LOAD_FROM_DICT_OR_GLOBALS]
	OpLoadLocals            // A = the locals mapping [LOAD_LOCALS]
	OpSetupAnnotations      // make __annotations__ in the locals when missing [SETUP_ANNOTATIONS]

	// Attributes.
	OpLoadAttr   // A = B.Names[C] [LOAD_ATTR]
	OpLoadMethod // A, A+1 = the method B.Names[C] unbound and B, or the attribute and NULL [LOAD_ATTR with the method flag]
	OpStoreAttr  // A.Names[B] = C [STORE_ATTR]
	OpDeleteAttr // del A.Names[B] [DELETE_ATTR]
	// A (and A+1 with Flags&1) = super(B+1, B+2).Names[C], where B holds
	// the global super; Flags&1 loads a method as OpLoadMethod does, and
	// Flags&2 calls super with the two arguments (else none) [LOAD_SUPER_ATTR].
	OpLoadSuperAttr
	// A, A+1 = the special method C of the type of B, unbound, and B (or
	// bound and NULL): C is 0 __enter__, 1 __exit__, 2 __aenter__,
	// 3 __aexit__ [LOAD_SPECIAL]
	OpLoadSpecial

	// Items.
	OpGetItem    // A = B[C] [BINARY_OP with NB_SUBSCR]
	OpStoreItem  // A[B] = C [STORE_SUBSCR]
	OpDeleteItem // del A[B] [DELETE_SUBSCR]

	// Unary operations.
	OpNegative // A = -B [UNARY_NEGATIVE]
	OpPositive // A = +B [CALL_INTRINSIC_1 INTRINSIC_UNARY_POSITIVE]
	OpInvert   // A = ~B [UNARY_INVERT]
	OpNot      // A = not B [TO_BOOL, UNARY_NOT]
	OpToBool   // A = bool(B) [TO_BOOL]

	// Binary operations: A = B op C [BINARY_OP]. The in-place ones are
	// those of augmented assignments.
	OpAdd
	OpSubtract
	OpMultiply
	OpTrueDivide
	OpFloorDivide
	OpRemainder
	OpPower
	OpLshift
	OpRshift
	OpAnd
	OpOr
	OpXor
	OpMatrixMultiply
	OpInplaceAdd
	OpInplaceSubtract
	OpInplaceMultiply
	OpInplaceTrueDivide
	OpInplaceFloorDivide
	OpInplaceRemainder
	OpInplacePower
	OpInplaceLshift
	OpInplaceRshift
	OpInplaceAnd
	OpInplaceOr
	OpInplaceXor
	OpInplaceMatrixMultiply

	// Comparisons: A = B op C [COMPARE_OP, IS_OP, CONTAINS_OP].
	OpLt
	OpLe
	OpEq
	OpNe
	OpGt
	OpGe
	OpIs
	OpIsNot
	OpIn
	OpNotIn

	// Jumps.
	OpJump          // go to A [JUMP_FORWARD]
	OpJumpBackward  // go to A, checking for interrupts first [JUMP_BACKWARD]
	OpJumpIfTrue    // go to B when A is true [POP_JUMP_IF_TRUE after TO_BOOL]
	OpJumpIfFalse   // go to B when A is false [POP_JUMP_IF_FALSE after TO_BOOL]
	OpJumpIfNone    // go to B when A is None [POP_JUMP_IF_NONE]
	OpJumpIfNotNone // go to B when A is not None [POP_JUMP_IF_NOT_NONE]

	// Iteration.
	OpGetIter          // A = iter(B) [GET_ITER]
	OpForIter          // A = next(B), or go to C when B is exhausted [FOR_ITER]
	OpGetYieldFromIter // A = the iterator of B for yield from [GET_YIELD_FROM_ITER]
	OpGetAIter         // A = B.__aiter__() [GET_AITER]
	OpGetANext         // A = the awaitable of B.__anext__() [GET_ANEXT]
	OpGetAwaitable     // A = the awaitable of B; C is 0, or 1 after __aenter__, 2 after __aexit__ [GET_AWAITABLE]
	OpEndAsyncFor      // end an async for whose exception A was raised by the iterator B: StopAsyncIteration ends the loop, others re-raise [END_ASYNC_FOR]

	// Calls.
	// A = the call of B with the C arguments B+2..B+C+1, after B+1 when it
	// is not NULL [CALL]
	OpCall
	// like OpCall, where the last len(B+C+2) arguments are passed by the
	// keywords of the tuple of names in B+C+2 [CALL_KW]
	OpCallKw
	// A = B(*B+2, **B+3), where B+3 may be NULL; B+1 is NULL
	// [CALL_FUNCTION_EX]
	OpCallEx
	OpLoadBuildClass // A = builtins.__build_class__ [LOAD_BUILD_CLASS]
	// A = a function of the code Consts[B]; Flags says which of these
	// follow in C, C+1, ... in this order: 0x01 defaults (a tuple), 0x02
	// keyword defaults (a dict), 0x04 annotations, 0x08 closure (a tuple of
	// cells), 0x10 __annotate__ [MAKE_FUNCTION, SET_FUNCTION_ATTRIBUTE]
	OpMakeFunction
	OpIntrinsic1 // A = the intrinsic C (INTRINSIC_* of CPython) of B [CALL_INTRINSIC_1]
	OpIntrinsic2 // A = the intrinsic C of B and B+1 [CALL_INTRINSIC_2]

	// Building values.
	OpBuildTuple         // A = the tuple of B..B+C-1 [BUILD_TUPLE]
	OpBuildList          // A = the list of B..B+C-1 [BUILD_LIST]
	OpBuildSet           // A = the set of B..B+C-1 [BUILD_SET]
	OpBuildMap           // A = the dict of the C pairs of keys and values B..B+2C-1 [BUILD_MAP]
	OpBuildString        // A = the concatenation of the strs B..B+C-1 [BUILD_STRING]
	OpBuildSlice         // A = the slice of B..B+C-1 (C is 2 or 3) [BUILD_SLICE]
	OpBuildInterpolation // A = the Interpolation of B (value), B+1 (expression), B+2 (format spec, with Flags&1), with the conversion Flags>>2 [BUILD_INTERPOLATION]
	OpBuildTemplate      // A = the Template of the strs tuple B and the interpolations tuple C [BUILD_TEMPLATE]
	OpListAppend         // A.append(B) [LIST_APPEND]
	OpSetAdd             // A.add(B) [SET_ADD]
	OpMapAdd             // A[B] = C [MAP_ADD]
	OpListExtend         // A.extend(B) [LIST_EXTEND]
	OpSetUpdate          // A.update(B) [SET_UPDATE]
	OpDictUpdate         // A.update(B) [DICT_UPDATE]
	OpDictMerge          // merge the mapping B into the dict A for the call of C, refusing repeated keywords [DICT_MERGE]

	// Formatting.
	OpConvertValue   // A = str(B), repr(B) or ascii(B) for C = 1, 2 or 3 [CONVERT_VALUE]
	OpFormatSimple   // A = format(B) [FORMAT_SIMPLE]
	OpFormatWithSpec // A = format(B, C) [FORMAT_WITH_SPEC]

	// Unpacking.
	OpUnpackSequence // A..A+C-1 = the C items of B [UNPACK_SEQUENCE]
	// A.. = the items of B, C&0xff before a starred list and C>>8 after it
	// [UNPACK_EX]
	OpUnpackEx

	// Returning and generators.
	OpReturn // return A [RETURN_VALUE]
	// yield B, and A = the value sent in on resumption; with Flags&1, the
	// yield of a yield from or await whose subiterator is C
	// [YIELD_VALUE, RESUME]
	OpYield
	// A = the result of sending A into the subiterator B (next(B) when A is
	// None and B is no generator or coroutine), going to C when B returns,
	// with A its return value [SEND, END_SEND]
	OpSend
	// A = the return value of the StopIteration B raised by throw() into
	// the subiterator of a yield from, which ends it, else re-raise B
	// [CLEANUP_THROW]
	OpCleanupThrow

	// Exceptions.
	OpRaise // raise A with the cause B, or re-raise the handled exception when A is -1 [RAISE_VARARGS]
	// re-raise the exception A; when B is not -1, it holds the index of the
	// instruction to report as raising it [RERAISE]
	OpReraise
	OpPushExcInfo   // A = the handled exception (or None); the handled exception = B [PUSH_EXC_INFO]
	OpPopExcept     // the handled exception = A [POP_EXCEPT]
	OpCheckExcMatch // A = whether the exception B matches the type or tuple C [CHECK_EXC_MATCH]
	OpCheckEgMatch  // A, A+1 = the match and the rest of the exception B for the type C [CHECK_EG_MATCH]
	// A = the result of calling the __exit__ B (bound, or unbound with self
	// in B+1 when it is not NULL) with the type, value and traceback of the
	// exception C [WITH_EXCEPT_START]
	OpWithExceptStart

	// Imports.
	OpImportName // A = the module Names[B] imported with the level C and the fromlist C+1; Flags is the lazy state (0 default, 1 lazy, 2 forced eager) [IMPORT_NAME]
	OpImportFrom // A = the attribute Names[C] of the module B, or its submodule [IMPORT_FROM]

	// Pattern matching.
	OpMatchClass    // A = the attributes of the subject B matched by the class B+1 with C positional patterns and the keyword names tuple B+2, or None [MATCH_CLASS]
	OpMatchMapping  // A = whether B is a mapping for match [MATCH_MAPPING]
	OpMatchSequence // A = whether B is a sequence for match [MATCH_SEQUENCE]
	OpMatchKeys     // A = the tuple of the values of the keys tuple C in the mapping B, or None [MATCH_KEYS]
	OpGetLen        // A = len(B) [GET_LEN]

	// Two-element slices (codegen.c's should_apply_two_element_slice_optimization:
	// a slice without step that is not constant). They come last so that the
	// numbers of the earlier operations, which pyc files hold, do not change.
	OpBinarySlice // A = B[C:C+1], where C and C+1 hold the start and the stop [BINARY_SLICE]
	OpStoreSlice  // A[B:B+1] = C, where B and B+1 hold the start and the stop [STORE_SLICE]

	// orochi's constant-operand forms, which no CPython instruction
	// corresponds to. The compiler turns a LoadConst whose constant is the
	// right operand of the next Add, Subtract or comparison into one of
	// these and keeps that next instruction: C packs the constant's
	// register (C>>16) and the constant's index in Consts (C&0xffff).
	// When both operands are small ints, the form computes A = B op
	// constant, stores the constant in its register as LoadConst does, and
	// skips the next instruction (with InstrFlagFusedBranch, it also takes
	// the branch after it). Otherwise it stores the constant and the next
	// instruction runs as it would after LoadConst, so every other operand,
	// error and traceback is that instruction's.
	OpAddConst      // A = B + Consts[C&0xffff]; C>>16 = Consts[C&0xffff]
	OpSubtractConst // A = B - Consts[C&0xffff]; C>>16 = Consts[C&0xffff]
	OpMultiplyConst // A = B * Consts[C&0xffff]; C>>16 = Consts[C&0xffff]
	OpGetItemConst  // A = B[Consts[C&0xffff]]; C>>16 = Consts[C&0xffff]

	OpLtConst // A = B < Consts[C&0xffff]; C>>16 = Consts[C&0xffff]
	OpLeConst // A = B <= Consts[C&0xffff]; C>>16 = Consts[C&0xffff]
	OpEqConst // A = B == Consts[C&0xffff]; C>>16 = Consts[C&0xffff]
	OpNeConst // A = B != Consts[C&0xffff]; C>>16 = Consts[C&0xffff]
	OpGtConst // A = B > Consts[C&0xffff]; C>>16 = Consts[C&0xffff]
	OpGeConst // A = B >= Consts[C&0xffff]; C>>16 = Consts[C&0xffff]

	// An adaptive positional call of one exact Python function whose code
	// binds its arguments directly. A, B and C are OpCall's operands.
	OpCallPySimple

	// An adaptive positional call of the exact len builtin. A, B and C are
	// OpCall's operands.
	OpCallLen

	// An adaptive positional call of a C function or method (CPython's
	// CALL_BUILTIN_*, CALL_METHOD_DESCRIPTOR_*, CALL_TYPE_1, CALL_ISINSTANCE,
	// CALL_LIST_APPEND and the like). A, B and C are OpCall's operands.
	OpCallNative

	opCount
)

// OpCount is the number of operations. The VM uses the next opcode value for
// its private instrumented-instruction marker, which therefore is a case of
// the dense jump table of the interpreter loop (monitoring.go).
const OpCount = int(opCount)

// OperandKind is the kind of one operand of an instruction.
type OperandKind uint8

const (
	OperandNone   OperandKind = iota
	OperandReg                // a register
	OperandRegOpt             // a register, or -1 for none
	OperandConst              // an index of Consts
	OperandName               // an index of Names
	OperandJump               // an instruction index
	OperandInt                // any other immediate integer
)

// OperandKinds describes A, B and C of every operation, in the operations'
// order above. The Flags operand is always an immediate.
var OperandKinds = [opCount][3]OperandKind{
	OpNop:                   {OperandNone, OperandNone, OperandNone},
	OpMove:                  {OperandReg, OperandReg, OperandNone},
	OpLoadConst:             {OperandReg, OperandConst, OperandNone},
	OpLoadInt:               {OperandReg, OperandInt, OperandNone},
	OpLoadNone:              {OperandReg, OperandNone, OperandNone},
	OpLoadNull:              {OperandReg, OperandNone, OperandNone},
	OpLoadCommonConstant:    {OperandReg, OperandInt, OperandNone},
	OpCheckFast:             {OperandReg, OperandNone, OperandNone},
	OpDeleteFast:            {OperandReg, OperandNone, OperandNone},
	OpLoadDeref:             {OperandReg, OperandReg, OperandNone},
	OpStoreDeref:            {OperandReg, OperandReg, OperandNone},
	OpDeleteDeref:           {OperandReg, OperandNone, OperandNone},
	OpLoadFromDictOrDeref:   {OperandReg, OperandReg, OperandReg},
	OpMakeCell:              {OperandReg, OperandNone, OperandNone},
	OpLoadName:              {OperandReg, OperandName, OperandNone},
	OpStoreName:             {OperandReg, OperandName, OperandNone},
	OpDeleteName:            {OperandNone, OperandName, OperandNone},
	OpLoadGlobal:            {OperandReg, OperandName, OperandNone},
	OpStoreGlobal:           {OperandReg, OperandName, OperandNone},
	OpDeleteGlobal:          {OperandNone, OperandName, OperandNone},
	OpLoadFromDictOrGlobals: {OperandReg, OperandReg, OperandName},
	OpLoadLocals:            {OperandReg, OperandNone, OperandNone},
	OpSetupAnnotations:      {OperandNone, OperandNone, OperandNone},
	OpLoadAttr:              {OperandReg, OperandReg, OperandName},
	OpLoadMethod:            {OperandReg, OperandReg, OperandName},
	OpStoreAttr:             {OperandReg, OperandName, OperandReg},
	OpDeleteAttr:            {OperandReg, OperandName, OperandNone},
	OpLoadSuperAttr:         {OperandReg, OperandReg, OperandName},
	OpLoadSpecial:           {OperandReg, OperandReg, OperandInt},
	OpGetItem:               {OperandReg, OperandReg, OperandReg},
	OpStoreItem:             {OperandReg, OperandReg, OperandReg},
	OpDeleteItem:            {OperandReg, OperandReg, OperandNone},
	OpNegative:              {OperandReg, OperandReg, OperandNone},
	OpPositive:              {OperandReg, OperandReg, OperandNone},
	OpInvert:                {OperandReg, OperandReg, OperandNone},
	OpNot:                   {OperandReg, OperandReg, OperandNone},
	OpToBool:                {OperandReg, OperandReg, OperandNone},
	OpAdd:                   {OperandReg, OperandReg, OperandReg},
	OpSubtract:              {OperandReg, OperandReg, OperandReg},
	OpMultiply:              {OperandReg, OperandReg, OperandReg},
	OpTrueDivide:            {OperandReg, OperandReg, OperandReg},
	OpFloorDivide:           {OperandReg, OperandReg, OperandReg},
	OpRemainder:             {OperandReg, OperandReg, OperandReg},
	OpPower:                 {OperandReg, OperandReg, OperandReg},
	OpLshift:                {OperandReg, OperandReg, OperandReg},
	OpRshift:                {OperandReg, OperandReg, OperandReg},
	OpAnd:                   {OperandReg, OperandReg, OperandReg},
	OpOr:                    {OperandReg, OperandReg, OperandReg},
	OpXor:                   {OperandReg, OperandReg, OperandReg},
	OpMatrixMultiply:        {OperandReg, OperandReg, OperandReg},
	OpInplaceAdd:            {OperandReg, OperandReg, OperandReg},
	OpInplaceSubtract:       {OperandReg, OperandReg, OperandReg},
	OpInplaceMultiply:       {OperandReg, OperandReg, OperandReg},
	OpInplaceTrueDivide:     {OperandReg, OperandReg, OperandReg},
	OpInplaceFloorDivide:    {OperandReg, OperandReg, OperandReg},
	OpInplaceRemainder:      {OperandReg, OperandReg, OperandReg},
	OpInplacePower:          {OperandReg, OperandReg, OperandReg},
	OpInplaceLshift:         {OperandReg, OperandReg, OperandReg},
	OpInplaceRshift:         {OperandReg, OperandReg, OperandReg},
	OpInplaceAnd:            {OperandReg, OperandReg, OperandReg},
	OpInplaceOr:             {OperandReg, OperandReg, OperandReg},
	OpInplaceXor:            {OperandReg, OperandReg, OperandReg},
	OpInplaceMatrixMultiply: {OperandReg, OperandReg, OperandReg},
	OpLt:                    {OperandReg, OperandReg, OperandReg},
	OpLe:                    {OperandReg, OperandReg, OperandReg},
	OpEq:                    {OperandReg, OperandReg, OperandReg},
	OpNe:                    {OperandReg, OperandReg, OperandReg},
	OpGt:                    {OperandReg, OperandReg, OperandReg},
	OpGe:                    {OperandReg, OperandReg, OperandReg},
	OpIs:                    {OperandReg, OperandReg, OperandReg},
	OpIsNot:                 {OperandReg, OperandReg, OperandReg},
	OpIn:                    {OperandReg, OperandReg, OperandReg},
	OpNotIn:                 {OperandReg, OperandReg, OperandReg},
	OpJump:                  {OperandJump, OperandNone, OperandNone},
	OpJumpBackward:          {OperandJump, OperandNone, OperandNone},
	OpJumpIfTrue:            {OperandReg, OperandJump, OperandNone},
	OpJumpIfFalse:           {OperandReg, OperandJump, OperandNone},
	OpJumpIfNone:            {OperandReg, OperandJump, OperandNone},
	OpJumpIfNotNone:         {OperandReg, OperandJump, OperandNone},
	OpGetIter:               {OperandReg, OperandReg, OperandNone},
	OpForIter:               {OperandReg, OperandReg, OperandJump},
	OpGetYieldFromIter:      {OperandReg, OperandReg, OperandNone},
	OpGetAIter:              {OperandReg, OperandReg, OperandNone},
	OpGetANext:              {OperandReg, OperandReg, OperandNone},
	OpGetAwaitable:          {OperandReg, OperandReg, OperandInt},
	OpEndAsyncFor:           {OperandReg, OperandReg, OperandNone},
	OpCall:                  {OperandReg, OperandReg, OperandInt},
	OpCallPySimple:          {OperandReg, OperandReg, OperandInt},
	OpCallLen:               {OperandReg, OperandReg, OperandInt},
	OpCallNative:            {OperandReg, OperandReg, OperandInt},
	OpCallKw:                {OperandReg, OperandReg, OperandInt},
	OpCallEx:                {OperandReg, OperandReg, OperandNone},
	OpLoadBuildClass:        {OperandReg, OperandNone, OperandNone},
	OpMakeFunction:          {OperandReg, OperandConst, OperandRegOpt},
	OpIntrinsic1:            {OperandReg, OperandReg, OperandInt},
	OpIntrinsic2:            {OperandReg, OperandReg, OperandInt},
	OpBuildTuple:            {OperandReg, OperandReg, OperandInt},
	OpBuildList:             {OperandReg, OperandReg, OperandInt},
	OpBuildSet:              {OperandReg, OperandReg, OperandInt},
	OpBuildMap:              {OperandReg, OperandReg, OperandInt},
	OpBuildString:           {OperandReg, OperandReg, OperandInt},
	OpBuildSlice:            {OperandReg, OperandReg, OperandInt},
	OpBuildInterpolation:    {OperandReg, OperandReg, OperandNone},
	OpBuildTemplate:         {OperandReg, OperandReg, OperandReg},
	OpListAppend:            {OperandReg, OperandReg, OperandNone},
	OpSetAdd:                {OperandReg, OperandReg, OperandNone},
	OpMapAdd:                {OperandReg, OperandReg, OperandReg},
	OpListExtend:            {OperandReg, OperandReg, OperandNone},
	OpSetUpdate:             {OperandReg, OperandReg, OperandNone},
	OpDictUpdate:            {OperandReg, OperandReg, OperandNone},
	OpDictMerge:             {OperandReg, OperandReg, OperandReg},
	OpConvertValue:          {OperandReg, OperandReg, OperandInt},
	OpFormatSimple:          {OperandReg, OperandReg, OperandNone},
	OpFormatWithSpec:        {OperandReg, OperandReg, OperandReg},
	OpUnpackSequence:        {OperandReg, OperandReg, OperandInt},
	OpUnpackEx:              {OperandReg, OperandReg, OperandInt},
	OpReturn:                {OperandReg, OperandNone, OperandNone},
	OpYield:                 {OperandReg, OperandReg, OperandRegOpt},
	OpSend:                  {OperandReg, OperandReg, OperandJump},
	OpCleanupThrow:          {OperandReg, OperandReg, OperandNone},
	OpRaise:                 {OperandRegOpt, OperandRegOpt, OperandNone},
	OpReraise:               {OperandReg, OperandRegOpt, OperandNone},
	OpPushExcInfo:           {OperandReg, OperandReg, OperandNone},
	OpPopExcept:             {OperandReg, OperandNone, OperandNone},
	OpCheckExcMatch:         {OperandReg, OperandReg, OperandReg},
	OpCheckEgMatch:          {OperandReg, OperandReg, OperandReg},
	OpWithExceptStart:       {OperandReg, OperandReg, OperandReg},
	OpImportName:            {OperandReg, OperandName, OperandReg},
	OpImportFrom:            {OperandReg, OperandReg, OperandName},
	OpMatchClass:            {OperandReg, OperandReg, OperandInt},
	OpMatchMapping:          {OperandReg, OperandReg, OperandNone},
	OpMatchSequence:         {OperandReg, OperandReg, OperandNone},
	OpMatchKeys:             {OperandReg, OperandReg, OperandReg},
	OpGetLen:                {OperandReg, OperandReg, OperandNone},
	OpBinarySlice:           {OperandReg, OperandReg, OperandReg},
	OpStoreSlice:            {OperandReg, OperandReg, OperandReg},
	OpAddConst:              {OperandReg, OperandReg, OperandInt},
	OpSubtractConst:         {OperandReg, OperandReg, OperandInt},
	OpMultiplyConst:         {OperandReg, OperandReg, OperandInt},
	OpGetItemConst:          {OperandReg, OperandReg, OperandInt},
	OpLtConst:               {OperandReg, OperandReg, OperandInt},
	OpLeConst:               {OperandReg, OperandReg, OperandInt},
	OpEqConst:               {OperandReg, OperandReg, OperandInt},
	OpNeConst:               {OperandReg, OperandReg, OperandInt},
	OpGtConst:               {OperandReg, OperandReg, OperandInt},
	OpGeConst:               {OperandReg, OperandReg, OperandInt},
}

// ConstFormOf returns the constant-operand form (see OpAddConst) of an Add,
// a Subtract or a comparison.
func ConstFormOf(op Op) (Op, bool) {
	switch {
	case op == OpAdd:
		return OpAddConst, true
	case op == OpSubtract:
		return OpSubtractConst, true
	case op == OpMultiply:
		return OpMultiplyConst, true
	case op == OpGetItem:
		return OpGetItemConst, true
	case op >= OpLt && op <= OpGe:
		return OpLtConst + (op - OpLt), true
	}
	return 0, false
}

// ConstFormBase returns the operation a constant-operand form stands for.
func ConstFormBase(op Op) (Op, bool) {
	switch {
	case op == OpAddConst:
		return OpAdd, true
	case op == OpSubtractConst:
		return OpSubtract, true
	case op == OpMultiplyConst:
		return OpMultiply, true
	case op == OpGetItemConst:
		return OpGetItem, true
	case op >= OpLtConst && op <= OpGeConst:
		return OpLt + (op - OpLtConst), true
	}
	return 0, false
}

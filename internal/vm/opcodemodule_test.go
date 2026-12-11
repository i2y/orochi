package vm

import (
	"path/filepath"
	"strconv"
	"testing"
)

// TestOpcodeModule compares _opcode with CPython's: the module's functions,
// documentation and descriptors, the opcode metadata predicates, the stack
// effects of real, specialized, instrumented and pseudo opcodes, the error
// messages and the argument parsing. orochi: ENABLE_SPECIALIZATION and
// ENABLE_SPECIALIZATION_FT are not compared: they are 0 because orochi has
// no specializing interpreter, where CPython's build has them.
func TestOpcodeModule(t *testing.T) {
	lib, err := filepath.Abs("../../third_party/cpython-src/Lib")
	if err != nil {
		t.Fatal(err)
	}
	checkSameAsCPython(t, `
import sys
sys.path.insert(0, `+strconv.Quote(lib)+`)
import _opcode
import opcode
import dis

def show(label, f, *args, **kw):
    try:
        r = f(*args, **kw)
    except Exception as e:
        print(label, type(e).__name__, str(e))
    else:
        print(label, repr(r))

print('names', [k for k in vars(_opcode) if not k.startswith('__')])
for k in [k for k in vars(_opcode) if not k.startswith('__')]:
    v = getattr(_opcode, k)
    print('name', k, type(v).__name__, getattr(v, '__name__', ''), getattr(v, '__text_signature__', ''))
print('module', _opcode.__name__, repr(_opcode.__doc__))
print('specconst types', type(_opcode.ENABLE_SPECIALIZATION).__name__, type(_opcode.ENABLE_SPECIALIZATION_FT).__name__)
print('nb', _opcode.get_nb_ops())
print('i1', _opcode.get_intrinsic1_descs())
print('i2', _opcode.get_intrinsic2_descs())
print('special', _opcode.get_special_method_names())
print('stats', _opcode.get_specialization_stats())
funcs = [_opcode.is_valid, _opcode.has_arg, _opcode.has_const, _opcode.has_name,
         _opcode.has_jump, _opcode.has_free, _opcode.has_local, _opcode.has_exc]
for op in [-100, -1, 0, 1, 17, 31, 44, 70, 121, 127, 128, 129, 196, 211, 212, 233, 234, 254, 255, 256, 257, 263, 264, 265, 266, 267, 512, 1000]:
    print('flags', op, [f(op) for f in funcs])
for op in [-1, 0, 1, 17, 31, 44, 46, 49, 70, 75, 77, 100, 119, 121, 128, 129, 196, 211, 212, 233, 234, 254, 255, 256, 257, 263, 264, 265, 266, 267, 30000]:
    for arg in [None, 0, 1, 2, 3, 255, 256, 2**31, 2**32+1, -(2**32+1)]:
        show('se', _opcode.stack_effect, op, arg)
    for jump in [None, False, True, 0, 1, 'x']:
        show('sej', _opcode.stack_effect, op, 0, jump=jump)
for args in [(), (1,), (1,2), (1,2,3), (1,2,3,4)]:
    show('secall', _opcode.stack_effect, *args)
show('sekw', _opcode.stack_effect, 31, jump=True)
show('sekw2', _opcode.stack_effect, opcode=31)
show('sekw3', _opcode.stack_effect, 31, oparg=0)
show('ivkw', _opcode.is_valid, opcode=31)
show('ivbadkw', _opcode.is_valid, opcodex=31)
show('ivtype', _opcode.is_valid, '31')
show('ivindex', _opcode.is_valid, True)
show('executor-type', _opcode.get_executor, object(), 0)
show('executor-code', _opcode.get_executor, (lambda: 0).__code__, 0)
show('executor-kw', _opcode.get_executor, code=(lambda: 0).__code__, offset=0)
show('executor-badoff', _opcode.get_executor, (lambda: 0).__code__, 'x')
print('opmap match', opcode.opmap['POP_TOP'], dis.opmap['POP_TOP'], opcode.opname[31])
print('lists', len(opcode.hasarg), len(opcode.hasconst), len(opcode.hasname), len(opcode.hasjump), len(opcode.hasfree), len(opcode.haslocal), len(opcode.hasexc))
print('excs', opcode.hasexc)
`)
}

// TestOpcodeGeneratedTables checks the generated metadata against the
// expectations of Lib/test/test__opcode.py that do not need the Python
// opcode module.
func TestOpcodeGeneratedTables(t *testing.T) {
	invalid := []int{-100, -1, 512, 513, 1000}
	for _, op := range invalid {
		if IS_VALID_OPCODE(op) || (op >= 0 && op < len(_PyOpcode_opcode_metadata) && OPCODE_HAS_ARG(op)) {
			t.Errorf("opcode %d valid or has an argument", op)
		}
	}
	for _, op := range []int{cpOpcode_CACHE, cpOpcode_POP_TOP, cpOpcode_IMPORT_NAME,
		cpOpcode_JUMP, cpOpcode_INSTRUMENTED_RETURN_VALUE} {
		if !IS_VALID_OPCODE(op) {
			t.Errorf("opcode %d (%s) invalid", op, _PyOpcode_OpName[op])
		}
	}
	if got := PyCompile_OpcodeStackEffect(cpOpcode_POP_TOP, 0); got != -1 {
		t.Errorf("stack_effect(POP_TOP) = %d, want -1", got)
	}
	if got := PyCompile_OpcodeStackEffect(cpOpcode_BUILD_SLICE, 2); got != -1 {
		t.Errorf("stack_effect(BUILD_SLICE, 2) = %d, want -1", got)
	}
	if got := PyCompile_OpcodeStackEffect(cpOpcode_BUILD_SLICE, 3); got != -2 {
		t.Errorf("stack_effect(BUILD_SLICE, 3) = %d, want -2", got)
	}
	if got := PyCompile_OpcodeStackEffect(30000, 0); got != PY_INVALID_STACK_EFFECT {
		t.Errorf("stack_effect(30000) = %d, want invalid", got)
	}
	if got := PyCompile_OpcodeStackEffectWithJump(cpOpcode_FOR_ITER, 0, -1); got != 1 {
		t.Errorf("stack_effect(FOR_ITER) = %d, want 1", got)
	}
	if got := PyCompile_OpcodeStackEffectWithJump(cpOpcode_JUMP_FORWARD, 0, 0); got != 0 {
		t.Errorf("stack_effect(JUMP_FORWARD, jump=False) = %d, want 0", got)
	}
}

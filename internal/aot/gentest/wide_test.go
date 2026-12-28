package gentest_test

import "testing"

// TestWideInts checks the code for ints past the int64s
// (../testdata/gen/wide.py): it prints what the interpreter prints, for ints on
// both sides of every limit, and for objects that are no ints.
func TestWideInts(t *testing.T) {
	_, c := kernelCompare(t, `
import sys, wide
sys.set_int_max_str_digits(0)

def show(name, *args):
    try:
        r = getattr(wide, name)(*args)
    except Exception as e:
        r = f'{type(e).__name__}: {e}'
    print(name, args, r)

ints = [0, 1, -1, 7, -10, 255, 2**31, 2**32 - 1, -2**32, 2**53 + 1, 2**61 - 1, 2**62, 2**63 - 1, -2**63, -2**63 + 1]
wides = [2**63, 2**64 - 1, 2**64, -2**63 - 1, -2**64, 2**100 + 12345, -3**80, 2**1100 + 7]

for a in ints:
    show('mul_const', a)
    for b in ints:
        for name in 'mask32', 'mask63', 'mask64', 'any_mask32', 'any_mask64', 'any_mixed', 'moved', 'signs':
            show(name, a, b)
        for m in ints[1:]:
            for name in 'mul_mod', 'add_mod', 'step_by_step':
                show(name, a, b, m)
        for m in 0, 97, -97, 2**63 - 1:
            show('kept', a, b, m)
            show('mul_add_mod', a, b, a, m)
            show('mul_add_mod', a, b, -2**63, m)
            show('sub_from_mod', a, b, 2**63 - 1, m)
            show('mul_bits', a, b, 12345, m)
            show('mul_bits', a, b, -2**63, m)
            for n in 0, 5, 63, 64, -1:
                show('mul_shift', a, b, n, m)
    for n in 0, 1, 40, 62, 63, 64, 100, -1:
        for m in 0, 97, -2**62:
            show('lshift_mod', a, n, m)
        show('rotated', a, n)
        show('shifted', a, n)

class Num(int):
    def __xor__(self, other):
        print('xor')
        return 5
    __rxor__ = __xor__
    def __and__(self, other):
        print('and')
        return 6
    def __mul__(self, other):
        print('mul')
        return 7
    def __add__(self, other):
        print('add')
        return 8

for a in wides + [Num(3), 1.5, True, None, 'a']:
    for b in 3, -3, 2**63 - 1, 2**64 + 5, Num(4), 2.5, False:
        for name in 'any_mask32', 'any_mask64', 'any_mixed', 'rotated', 'mask32', 'mask63', 'mask64', 'signs', 'moved':
            show(name, a, b)
        show('mul_mod', a, b, 97)
        show('mul_add_mod', 5, a, b, 97)
        show('mul_mod', 5, 6, a)

for b in 2, 3, 2**61, 2**62 + 1:
    for e in 0, 1, 10, 2**61 - 3:
        for m in 1, 2**61 - 1, 2**63 - 25, 1000000007:
            show('pow_mod', b, e, m)

show('fnv', range(300))
show('fnv', [1, -5, 2**70, True, 3] * 20)
show('fnv', [1, 2, 3.5])
for s in 0, 42, 2**64 - 1, 2**70, -5, 1.5:
    show('split_mix', s, 50)
    show('xor_shift', s, 50)
for m in 1, 2**61 - 1, 2**63 - 25, 0:
    show('digest', 'hello, world' * 20, m)
for n in 0, 5, 91, 92, 93, 94, 300, 2000:
    show('fib', n, 0, 1)
    show('fib', n, 1.0, 2)
    show('fib', n, 2**62, -2**63)
    show('factorial', n)
for n in 5, 300:
    for k in 2, -3, 10, 2**62:
        show('powers', n, k)
for x in 0, 10**18, 10**19, 3**200, 7**900:
    show('digits', x)
for n in 0, 1, 2, 3, 10, 100:
    show('back_again', n)
`)
	aotCheckRan(t, c, funcIndex("wide.mul_mod"), funcIndex("wide.any_mask64"), funcIndex("wide.fnv"), funcIndex("wide.split_mix"))
}

package gentest_test

import (
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/aot"
)

// TestTextStops checks the stops of the operations on strs: the interpreter
// goes on from the instruction and raises its exception there.
func TestTextStops(t *testing.T) {
	out, c := kernelCompare(t, `
import traceback
import text

def show(label, f):
    try:
        r = f()
    except BaseException as e:
        print(label, 'raises', type(e).__name__, e)
        print(''.join(traceback.format_exception(e)), end='')
    else:
        print(label, type(r).__name__, ascii(r))

show('item', lambda: text.item('abc', 3))
show('item of an empty str', lambda: text.item_last(''))
show('repeat', lambda: text.repeat('ab', 2**62))
show('repeat of a wide str', lambda: text.repeat('\U0001f600', 2**62))
show('repeat out of memory', lambda: text.repeat('a', 2**63 - 1))
show('repeat of an empty str', lambda: text.repeat('', 2**62))
show('repeat in place', lambda: text.repeat_in_place('ab', 2**62))
show('chr', lambda: text.chr_of(0x110000))
show('chr of a negative int', lambda: text.chr_of(-1))
show('step', lambda: text.step_by('abc', 0))
show('the loop goes on', lambda: text.chars_step('abcdef', 7))
show('the loop stops', lambda: text.chars_step('a\U0001f600cdef', 3))

class S(str):
    def __len__(self):
        return 77
    def __eq__(self, other):
        return 'called'
    __hash__ = str.__hash__

show('a subclass of str', lambda: text.length(S('abc')))
show('a subclass of str, ==', lambda: text.eq(S('abc'), 'abc'))
show('a subclass of str, ==, second', lambda: text.eq('abc', S('abc')))
show('a subclass of str, [:]', lambda: text.sub_all(S('abc')))
show('no str', lambda: text.length([1, 2]))
`)
	aotCheckOutput(t, out, "item raises IndexError string index out of range",
		"repeat raises OverflowError repeated string is too long",
		"repeat out of memory raises MemoryError",
		"repeat of an empty str str ''\n",
		"chr raises ValueError chr() arg not in range(0x110000)",
		"step raises ValueError slice step cannot be zero",
		"the loop goes on int 158\n",
		"the loop stops raises ZeroDivisionError",
		"a subclass of str int 77\n", "a subclass of str, == str 'called'\n",
		"no str int 2\n")
	checkStops(t, c, []stopCase{
		{"text", "item", aot.StopIndex, 0, "before"},
		{"text", "item_last", aot.StopIndex, 0, "before"},
		{"text", "repeat", aot.StopStr, 0, "before"},
		{"text", "repeat_in_place", aot.StopStr, 0, "before"},
		{"text", "chr_of", aot.StopBuiltinError, 0, "before"},
		{"text", "step_by", aot.StopStr, 0, "before"},
		{"text", "chars_step", aot.StopZeroDivisor, 0, "before"},
	})
}

// TestTextSharing checks that the strs that compiled code makes share
// objects where the interpreter's do: the empty str, the characters below
// 256, the operands that an operation returns unchanged, and the constants.
func TestTextSharing(t *testing.T) {
	kernelCompare(t, `
import sys
import text

wide = 'a\u3042\U0001f600'
latin = 'a\xe9\xff'
for s in '', 'a', '\xe9', '\u3042', 'ab', latin, wide, 'abc' * 50:
    print(ascii(s[:4]), text.sub(s, 0, len(s)) is s, text.sub(s, 1, 1) is '',
          text.step_by(s, 1) is s, text.repeat(s, 1) is s, text.repeat(s, 0) is '',
          text.concat(s, '') is s, text.concat('', s) is s, text.sub(s, 0, 1) is text.sub(s, 0, 1),
          [text.item(s, i) is s[i] for i in range(len(s))][:4],
          [a is b for a, b in zip(text.step_back(s), s[::-1])][:4])
for i in 0, 65, 255, 256, 0x3042, 0xd800, 0x10ffff:
    print(i, text.chr_same(i), text.chr_of(i) is chr(i))
print(text.const_one() is 'x', text.const_empty() is '', text.const_ascii() is text.const_ascii(),
      text.const_ascii() is sys.intern('hel' + 'lo'), text.const_wide() is text.const_wide(),
      text.const_in_loop(2) is text.const_in_loop(4), text.const_in_loop(2) is sys.intern('od' + 'd'))
print(text.either('', wide) is wide, text.both(wide, latin) is latin, text.is_same(wide, wide))
`)
}

// TestTextLong checks strs that grow in a loop, whose memory the result of a
// concatenation can share with its first operand, and long strs.
func TestTextLong(t *testing.T) {
	kernelCompare(t, `
import text

def digest(s):
    h = 0
    for i, c in enumerate(s):
        h = (h * 1000003 + ord(c) + i) % (2**61 - 1)
    return len(s), h

for unit in 'a', 'xyz', '\xe9', '\u3042b', '\U0001f600':
    r = text.concat_loop(unit, 5000)
    print(digest(r), r == unit * 5000, hash(r) == hash(unit * 5000))
    first = text.concat(r, 'x')
    second = text.concat(r, '\u3042')
    third = text.concat(r, unit)
    print(digest(first), digest(second), digest(third), digest(r), hash(r) == hash(unit * 5000))
    print(digest(text.concat_two_ends(unit, 700)), digest(text.step_back(r)), digest(text.step_by(r, 7)),
          text.has(r, unit * 3), text.has(r, 'nothing'), text.chars_count(r, unit), text.length(text.repeat(r, 3)))
    print(text.concat_shared(r, unit), text.eq(r, unit * 5000), text.lt(r, r + 'a'), text.lt(r + 'a', r))
`)
}

// TestFormatStops checks the stops of f-strings, % and the conversions of
// strs to numbers, and what a deferred part of an f-string is when a later part
// stops: the interpreter goes on with the strs of the parts before it.
func TestFormatStops(t *testing.T) {
	out, c := kernelCompare(t, `
import traceback
import formats

def show(label, f):
    try:
        r = f()
    except BaseException as e:
        print(label, 'raises', type(e).__name__, e)
        print(''.join(traceback.format_exception(e)), end='')
    else:
        print(label, type(r).__name__, ascii(r))

show('int', lambda: formats.num_int('12x'))
show('large int', lambda: formats.num_int('1' * 30))
show('base', lambda: formats.num_base('12', 1))
show('float', lambda: formats.num_float(''))
show('spec', lambda: formats.f_spec_wrong('a'))
show('spec of None', lambda: formats.f_spec_none(2))
show('spec of the loop', lambda: formats.spec_int(5, '9' * 30))
show('percent', lambda: formats.percent_wrong('a'))
show('percent of a large float', lambda: formats.percent_int_of_float(1e300))
show('percent of nan', lambda: formats.percent_int_of_float(float('nan')))
show('later part', lambda: formats.f_quotient(12, 0))
show('later call', lambda: formats.f_call(7, 0))
show('large sum', lambda: formats.f_ints(2**63 - 1, 1))
show('large square', lambda: formats.f_loop(3))

print([formats.f_bool(b) is str(b) for b in (True, False)], [formats.str_bool(b) is repr(b) for b in (True, False)],
      formats.f_none(), formats.str_none() is str(None), formats.str_int(5) is formats.str_int(5), str(5) is str(5),
      [formats.format_text('%s', s) is s for s in ('a', 'ab', '')], ['%s' % s is s for s in ('a', 'ab', '')])
`)
	aotCheckOutput(t, out, "int raises ValueError invalid literal for int() with base 10: '12x'",
		"large int int "+strings.Repeat("1", 30)+"\n", "later part raises ZeroDivisionError",
		"later call raises ZeroDivisionError", "large sum str '9223372036854775807 + 1 = 9223372036854775808\\n'\n",
		"percent raises TypeError format argument: %d requires a real number, not str")
	checkStops(t, c, []stopCase{
		{"formats", "num_int", aot.StopStr, 0, "before"},
		{"formats", "num_base", aot.StopStr, 0, "before"},
		{"formats", "num_float", aot.StopStr, 0, "before"},
		{"formats", "f_spec_wrong", aot.StopStr, 0, "before"},
		{"formats", "f_spec_none", aot.StopStr, 0, "before"},
		{"formats", "spec_int", aot.StopStr, 0, "before"},
		{"formats", "percent_wrong", aot.StopStr, 0, "before"},
		{"formats", "f_quotient", aot.StopZeroDivisor, 0, "before"},
		{"formats", "f_ints", aot.StopIntOverflow, 0, "before"},
	})
}

// TestBytesStops checks the stops of the operations on bytes and bytearrays,
// and that a bytearray whose bytes a memoryview holds keeps them.
func TestBytesStops(t *testing.T) {
	out, c := kernelCompare(t, `
import traceback
import octets

def show(label, f):
    try:
        r = f()
    except BaseException as e:
        print(label, 'raises', type(e).__name__, e)
        print(''.join(traceback.format_exception(e)), end='')
    else:
        print(label, type(r).__name__, r)

show('index', lambda: octets.b_item(b'abc', 3))
show('step', lambda: octets.b_step(b'abc', 0))
show('value', lambda: octets.a_store(bytearray(b'abc'), 1, 256))
show('place', lambda: octets.a_store(bytearray(b'abc'), 5, 1))
show('no byte', lambda: octets.b_has_int(b'abc', 300))
show('negative count', lambda: octets.width_bytes(-1))
show('constant', lambda: octets.b_constant(16))

a = bytearray(b'abc')
view = memoryview(a)
show('view', lambda: octets.a_extend_in_place(a, b'de'))
show('store with a view', lambda: octets.a_store(a, 0, 90))
print(a, bytes(view))
view.release()
show('no view', lambda: octets.a_extend_in_place(a, b'de'))
print(a)

show('not found', lambda: octets.b_index(b'abc', b'x'))
show('join', lambda: octets.b_join_ints(b'-', [1]))
show('no separator', lambda: octets.b_split(b'a b', b''))
show('no part', lambda: octets.b_partition(b'a b', b''))
show('no utf-8', lambda: octets.b_decode(b'ab\xff'))
show('no ascii', lambda: octets.b_decode_ascii(b'ab\xe9'))
show('large', lambda: octets.a_append(bytearray(b'x'), 256))
show('empty', lambda: octets.a_pop(bytearray()))
show('itself', lambda: octets.a_extend_itself(bytearray(b'xy')))
view = memoryview(a)
show('append with a view', lambda: octets.a_append(a, 1))
show('extend with a view', lambda: octets.a_extend(a, b'xyz'))
show('pop with a view', lambda: octets.a_pop(a))
show('clear with a view', lambda: octets.a_clear(a))
print(a, bytes(view))
view.release()
show('clear', lambda: octets.a_clear(a))

print([octets.b_slice(b, 0, 9) is b for b in (b'ab', b'a', b'', bytes([1, 2]))], octets.b_slice(b'abc', 1, 1) is bytes(),
      octets.b_slice(b'abc', 1, 2) is octets.b_slice(b'xbx', 1, 2), octets.b_concat(b'', a_b := bytes([7, 8])) is a_b)
`)
	aotCheckOutput(t, out, "index raises IndexError index out of range", "step raises ValueError slice step cannot be zero",
		"value raises ValueError byte must be in range(0, 256)", "place raises IndexError bytearray index out of range",
		"negative count raises ValueError negative count", "view raises BufferError", "store with a view bytearray bytearray(b'Zbc')",
		"not found raises ValueError subsection not found", "join raises TypeError sequence item 0", "no separator raises ValueError empty separator", "no part raises ValueError empty separator", "no utf-8 raises UnicodeDecodeError", "no ascii raises UnicodeDecodeError",
		"large raises ValueError byte must be in range(0, 256)", "empty raises IndexError pop from empty bytearray", "itself bytearray bytearray(b'xyxy')",
		"append with a view raises BufferError", "extend with a view raises BufferError", "pop with a view raises BufferError", "clear with a view raises BufferError")
	checkStops(t, c, []stopCase{
		{"octets", "b_item", aot.StopIndex, 0, "before"},
		{"octets", "b_step", aot.StopStr, 0, "before"},
		{"octets", "a_store", aot.StopIndex, 0, "before"},
		{"octets", "b_has_int", aot.StopStr, 0, "before"},
		{"octets", "width_bytes", aot.StopStr, 0, "before"},
		{"octets", "a_extend_in_place", aot.StopStr, 0, "before"},
		{"octets", "b_index", aot.StopStr, 0, "before"},
		{"octets", "b_join_ints", aot.StopStr, 0, "before"},
		{"octets", "b_split", aot.StopStr, 0, "before"},
		{"octets", "b_partition", aot.StopStr, 0, "before"},
		{"octets", "b_decode", aot.StopStr, 0, "before"},
		{"octets", "a_append", aot.StopStr, 0, "before"},
		{"octets", "a_extend", aot.StopStr, 0, "before"},
		{"octets", "a_extend_itself", aot.StopStr, 0, "before"},
		{"octets", "a_pop", aot.StopIndex, 0, "before"},
		{"octets", "a_pop", aot.StopStr, 0, "before"},
		{"octets", "a_clear", aot.StopStr, 0, "before"},
	})
}

// TestMethodStops checks the stops of the methods of str: the interpreter makes
// the call and raises.
func TestMethodStops(t *testing.T) {
	out, c := kernelCompare(t, `
import codecs, traceback
import words

def show(label, f):
    try:
        r = f()
    except BaseException as e:
        print(label, 'raises', type(e).__name__, e)
        print(''.join(traceback.format_exception(e)), end='')
    else:
        print(label, type(r).__name__, ascii(r))

show('split', lambda: words.m_split_at('abc', ''))
show('split some', lambda: words.m_split_some('abc', '', 2))
show('partition', lambda: words.m_partition('abc', ''))
show('index', lambda: words.m_index('abc', 'x'))
show('rindex', lambda: words.m_rindex('abc', 'x'))
show('fill', lambda: words.m_pad_with('abc', 5, 'xy'))
show('empty fill', lambda: words.m_pad_with('abc', 5, ''))
show('join', lambda: words.m_join(['a', 1], '-'))
show('join of a subclass', lambda: words.m_join([type('S', (str,), {'__str__': lambda self: 'no'})('a'), 'b'], '-'))
show('width', lambda: words.m_pad('abc', 2**62))
show('surrogate', lambda: words.m_encode('a\ud800'))

def handler(e):
    print('handler', e.object == 'a\ud800', e.start, e.end)
    return '?', e.end
strict = codecs.lookup_error('strict')
codecs.register_error('strict', handler)
show('handler', lambda: words.m_encode('a\ud800'))
codecs.register_error('strict', strict)

s = 'ab'
print(words.m_strip_same(s), words.m_strip_same(' ab'), words.m_strip_none(s) is s, words.m_replace_some(s, 'x', 5) is s,
      [words.m_upper(c) is c for c in ('A', 'AB', '')], [w is c for w, c in zip(words.m_split('a,b'), 'ab')])
`)
	aotCheckOutput(t, out, "split raises ValueError empty separator", "partition raises ValueError empty separator",
		"index raises ValueError substring not found", "fill raises TypeError The fill character must be exactly one character long",
		"join raises TypeError sequence item 1: expected str instance, int found", "surrogate raises UnicodeEncodeError", "width raises MemoryError")
	checkStops(t, c, []stopCase{
		{"words", "m_split_at", aot.StopStr, 0, "before"},
		{"words", "m_partition", aot.StopStr, 0, "before"},
		{"words", "m_index", aot.StopStr, 0, "before"},
		{"words", "m_rindex", aot.StopStr, 0, "before"},
		{"words", "m_pad_with", aot.StopStr, 0, "before"},
		{"words", "m_join", aot.StopStr, 0, "before"},
		{"words", "m_pad", aot.StopStr, 0, "before"},
		{"words", "m_encode", aot.StopStr, 0, "before"},
	})
}

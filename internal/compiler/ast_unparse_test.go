package compiler

// Tests of ast_unparse.go against CPython 3.14: the strings that
// `from __future__ import annotations` makes of annotations. CPython is
// asked for repr(annotation string) after running a module; orochi's
// strings are compared through ast.ReprStr, a translation of unicode_repr,
// so that lone surrogates and non-ASCII text compare exactly.

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"math/big"
	"os/exec"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/ast"
	"github.com/i2y/orochi/internal/bytecode"
	"github.com/i2y/orochi/internal/cpytest"
	"github.com/i2y/orochi/internal/parser"
)

// unparseCorpus holds annotation expressions covering every expression kind
// and precedence boundary of ast_unparse.c, constants of every type, and
// f-strings and t-strings. CPython accepts each one as the annotation of a
// variable, a parameter and a return value, in a module and in a class.
var unparseCorpus = []string{
	// Names, attributes, calls, subscripts, slices and starred items in subscripts.
	`int`,
	`x`,
	`x.y`,
	`x.y.z`,
	`typing.List[int]`,
	`list[int]`,
	`dict[str, int]`,
	`dict[str, list[int]]`,
	`tuple[int, ...]`,
	`tuple[()]`,
	`tuple[(int, str)]`,
	`tuple[int,]`,
	`tuple[*Ts]`,
	`tuple[int, *Ts]`,
	`tuple[*Ts, int]`,
	`tuple[*tuple[int, ...]]`,
	`Callable[[int, str], bool]`,
	`Callable[..., int]`,
	`Callable[[], None]`,
	`Optional['C']`,
	`"C"`,
	`'C'`,
	`'List[int]'`,
	`Literal[1, 2, 3]`,
	`Literal['a', "b"]`,
	`Annotated[int, x > 0]`,
	`Annotated[list[int], f(1), 'doc']`,
	`f()`,
	`f(a)`,
	`f(a, b)`,
	`f(*a)`,
	`f(**k)`,
	`f(a=1)`,
	`f(a, *b, c=1, **d)`,
	`f(*a, *b, **c, **d)`,
	`f(a, b=c, *d, **e)`,
	`f(**a, b=1)`,
	`f(b=1, **a)`,
	`f(*a, b)`,
	`f(a, *b, c)`,
	`f(a)(b)`,
	`f()()`,
	`f(x for x in y)`,
	`f((x for x in y))`,
	`f((x for x in y), 1)`,
	`f(1, (x for x in y))`,
	`f(a=(x for x in y))`,
	`f(*(x for x in y))`,
	`f(x for x in y)(z)`,
	`(lambda: 1)()`,
	`f(lambda: 1)`,
	`f(lambda x: x, y)`,
	`f(x if y else z)`,
	`f((x, y))`,
	`f([x, y])`,
	`f(not x)`,
	`f(-x)`,
	`x[0]`,
	`x[-1]`,
	`x[i + 1]`,
	`x[a, b]`,
	`x[(a, b)]`,
	`x[(a, b), c]`,
	`x[a, (b, c)]`,
	`x[()]`,
	`x[(a,)]`,
	`x[a,]`,
	`x[((a,),)]`,
	`x[*a]`,
	`x[*a, b]`,
	`x[a, *b]`,
	`x[*a, *b]`,
	`x[*(a, b)]`,
	`x[*a or b]`,
	`x[1:2]`,
	`x[:]`,
	`x[::]`,
	`x[1:]`,
	`x[:2]`,
	`x[::2]`,
	`x[1::]`,
	`x[:2:]`,
	`x[1:2:3]`,
	`x[a:b, c:d]`,
	`x[:, 1]`,
	`x[1:2, ::3]`,
	`x[lambda: 1:2]`,
	`x[a if b else c:d]`,
	`x[a:b if c else d]`,
	`x[a or b:c and d]`,
	`x[::-1]`,
	`x[-1:-2:-3]`,
	`x[...]`,
	`x[..., 1]`,
	`x[1][2]`,
	`x[1].y`,
	`x.y[1]`,
	`x.y()`,
	`x()[1]`,
	`x()[1:2].y()`,
	`x[y][z]`,
	`x(y)(z)`,
	`x.y(z).w[v]`,
	`[x][0]`,
	`{x: y}[z]`,
	`(x for x in y).send`,
	// None, True, False, Ellipsis and ints (big ones too).
	`None`,
	`True`,
	`False`,
	`...`,
	`0`,
	`1`,
	`-1`,
	`+1`,
	`~1`,
	`123456789012345678901234567890`,
	`-123456789012345678901234567890`,
	`1000000000000000000000000000000000000000000000000000000000000000`,
	`0x10`,
	`0o17`,
	`0b101`,
	`0B101`,
	`0XFF`,
	`1_000_000`,
	`0xdeadbeef`,
	`0xffffffffffffffffffffffffffffffff`,
	`-0x8000000000000000`,
	`9007199254740993`,
	`10**100`,
	`2 ** 64`,
	// Floats: shortest repr, exponents, infinity (1e309), -0.0.
	`1.0`,
	`1.5`,
	`0.1`,
	`.5`,
	`1.`,
	`1e10`,
	`1E10`,
	`1e16`,
	`1e15`,
	`1e17`,
	`1e-5`,
	`1e-4`,
	`1e-7`,
	`0.0001`,
	`123e45`,
	`1e22`,
	`1.5e300`,
	`1e309`,
	`-1e309`,
	`1e400`,
	`1e308 * 10`,
	`-0.0`,
	`0.0`,
	`00.0`,
	`1.7976931348623157e308`,
	`5e-324`,
	`2.2250738585072014e-308`,
	`123456789.123456789`,
	`0.30000000000000004`,
	`9007199254740993.0`,
	`1_000.000_1`,
	// Complex numbers.
	`1j`,
	`1.5j`,
	`0j`,
	`-1j`,
	`1e309j`,
	`-1e309j`,
	`1e400j`,
	`1+2j`,
	`1e-10j`,
	`3.14j`,
	`1_0j`,
	`1J`,
	`1e10j`,
	`1.5e300j`,
	`5e-324j`,
	`(1j).imag`,
	`1j.imag`,
	// Strings: quotes, backslashes, control and non-ASCII characters, surrogates,
	// prefixes (the u kind), implicit concatenation.
	`'a'`,
	`"a"`,
	`'a"b'`,
	`"a'b"`,
	`'a\'b"c'`,
	`"a'b\"c"`,
	`'\\'`,
	`'\n\t\r'`,
	`'\x00'`,
	`'\x01\x1f'`,
	`'\x7f'`,
	`'\x80'`,
	`'\x9f'`,
	`'\xa0'`,
	`'\xad'`,
	`'\xff'`,
	`'é'`,
	`'日本語'`,
	`'\u0100'`,
	`'\u2028'`,
	`'\u2029'`,
	`'\u00a0'`,
	`'\u3000'`,
	`'\ufeff'`,
	`'\uffff'`,
	`'\U0001F600'`,
	`'\U000e0001'`,
	`'\U0010ffff'`,
	`'\U0001d11e'`,
	`'\ud800'`,
	`'\udfff'`,
	`'\ud83d\ude00'`,
	`'\N{BULLET}'`,
	`'a' 'b'`,
	`'a' "b'"`,
	`u'abc'`,
	`u'a' 'b'`,
	`'a' u'b'`,
	`U'x'`,
	`r'\d'`,
	`R'\n'`,
	`'''triple'''`,
	`"""triple "quote" """`,
	`'''a'b"c'''`,
	`''`,
	`""`,
	`' '`,
	`'{'`,
	`'{x}'`,
	`'}'`,
	`'\\n'`,
	`'\'"'`,
	// Bytes.
	`b''`,
	`b'abc'`,
	`b"a'b"`,
	`b'a"b'`,
	`b'a\'b"c'`,
	`b'\x00\xff'`,
	`b'\\'`,
	`b'\n\t\r'`,
	`b'\x7f\x80'`,
	`b'a' b'b'`,
	`rb'\d'`,
	`br'\n'`,
	`B'X'`,
	`b'{}'`,
	// Unary operators and their boundaries with ** and with primaries.
	`-x`,
	`+x`,
	`~x`,
	`not x`,
	`- -x`,
	`-(-x)`,
	`--x`,
	`-+x`,
	`+-x`,
	`not not x`,
	`not -x`,
	`-(not x)`,
	`~-x`,
	`~~x`,
	`-x ** 2`,
	`(-x) ** 2`,
	`-(x ** 2)`,
	`-1 ** 2`,
	`(-1) ** 2`,
	`-(1 ** 2)`,
	`2 ** -1`,
	`2 ** -x`,
	`x ** -y ** z`,
	`x ** (-y) ** z`,
	`(x ** -y) ** z`,
	`-x * y`,
	`(-x) * y`,
	`-(x * y)`,
	`-(x + y)`,
	`not x == y`,
	`(not x) == y`,
	`not (x == y)`,
	`-x.y`,
	`(-x).y`,
	`-x[0]`,
	`(-x)[0]`,
	`-f()`,
	`(-f)()`,
	`-x ** -y`,
	`not x ** y`,
	// Binary operators: precedence and associativity (** is right-associative).
	`x + y`,
	`x - y`,
	`x * y`,
	`x @ y`,
	`x / y`,
	`x % y`,
	`x // y`,
	`x ** y`,
	`x << y`,
	`x >> y`,
	`x | y`,
	`x ^ y`,
	`x & y`,
	`x + y + z`,
	`x + (y + z)`,
	`(x + y) + z`,
	`x - y - z`,
	`x - (y - z)`,
	`x * y + z`,
	`x * (y + z)`,
	`(x + y) * z`,
	`x + y * z`,
	`x / y / z`,
	`x / (y / z)`,
	`x // y // z`,
	`x // (y // z)`,
	`x % y % z`,
	`x % (y % z)`,
	`x ** y ** z`,
	`(x ** y) ** z`,
	`x ** (y ** z)`,
	`x << y >> z`,
	`x << (y >> z)`,
	`x | y ^ z & w`,
	`(x | y) ^ z`,
	`x | (y ^ z)`,
	`(x ^ y) & z`,
	`x & (y | z)`,
	`x + y << z`,
	`x + (y << z)`,
	`(x << y) + z`,
	`x << y + z`,
	`(x << y) | z`,
	`x << (y | z)`,
	`x | y | z`,
	`x | (y | z)`,
	`x & y & z`,
	`x & (y & z)`,
	`x ^ y ^ z`,
	`x ^ (y ^ z)`,
	`int | str`,
	`int | None`,
	`list[int] | None`,
	`x @ y @ z`,
	`x @ (y @ z)`,
	`x * y @ z`,
	`x * (y @ z)`,
	`x - -y`,
	`x + +y`,
	`x - ~y`,
	`x ** ~y`,
	`x * -y`,
	`(x + y) ** 2`,
	`x ** (y + 2)`,
	`'%s' % x`,
	`'%s %s' % (x, y)`,
	// Boolean operators and not.
	`x and y`,
	`x or y`,
	`x and y and z`,
	`x or y or z`,
	`x and y or z`,
	`x and (y or z)`,
	`(x or y) and z`,
	`x or y and z`,
	`(x and y) or z`,
	`(x or y) or z`,
	`x or (y or z)`,
	`(x and y) and z`,
	`x and (y and z)`,
	`not x and y`,
	`not (x and y)`,
	`x and not y`,
	`not x or not y`,
	`not (x or y)`,
	// Comparisons.
	`x < y`,
	`x < y < z`,
	`x == y`,
	`x != y`,
	`x <= y`,
	`x >= y`,
	`x > y`,
	`x is y`,
	`x is not y`,
	`x in y`,
	`x not in y`,
	`x < y == z != w`,
	`x < y <= z > w >= v is u is not t in s not in r`,
	`(x < y) < z`,
	`x < (y < z)`,
	`x < y and y < z`,
	`(x and y) < z`,
	`x < (y and z)`,
	`x + 1 < y * 2`,
	`x | y < z`,
	`x < y | z`,
	`not x < y`,
	`(not x) < y`,
	`x == (not y)`,
	`(x == y) == z`,
	`x == (y == z)`,
	`x is (not y)`,
	// Conditional expressions.
	`x if y else z`,
	`(x if y else z) if w else v`,
	`x if (y if z else w) else v`,
	`x if y else (z if w else v)`,
	`x if y else z if w else v`,
	`(x if y else z) + 1`,
	`x + (y if z else w)`,
	`(x if y else z)[0]`,
	`(x if y else z).w`,
	`(x if y else z)()`,
	`x if y or z else w`,
	`x or y if z else w`,
	`(x or y) if z else w`,
	`x if (y, z) else w`,
	`not x if y else z`,
	`x if not y else z`,
	// Lambdas: every kind of parameter, defaults, nesting; yield and named
	// expressions inside them (an annotation itself may not hold them).
	`lambda: 1`,
	`lambda x: x`,
	`lambda x, y: x + y`,
	`lambda x=1: x`,
	`lambda x, y=1: x`,
	`lambda x=1, y=2: x`,
	`lambda x, /: x`,
	`lambda x, /, y: x`,
	`lambda x=1, /, y=2: x`,
	`lambda x, y=1, /, z=2: x`,
	`lambda x, /, *, y: x`,
	`lambda x, /, *a: x`,
	`lambda x, /, **k: x`,
	`lambda *args: args`,
	`lambda *, x: x`,
	`lambda *, x=1: x`,
	`lambda *, x, y=1: x`,
	`lambda *, x=1, y: x`,
	`lambda *a, x, y=1, **kw: x`,
	`lambda **kw: kw`,
	`lambda x, **kw: x`,
	`lambda x, *a: x`,
	`lambda x, *a, **k: x`,
	`lambda x=(1, 2): x`,
	`lambda x=(): x`,
	`lambda x=(1,): x`,
	`lambda x=lambda: 1: x`,
	`lambda x=(y if z else w): x`,
	`lambda x=y if z else w: x`,
	`lambda x=(y, z): x`,
	`lambda *, x=lambda: 1: x`,
	`lambda x=-1: x`,
	`lambda x=not y: x`,
	`lambda: lambda: 1`,
	`lambda: (lambda: 1)()`,
	`lambda: x if y else z`,
	`(lambda: x) if y else z`,
	`lambda: (x, y)`,
	`lambda: [x, y]`,
	`lambda: (yield)`,
	`lambda: (yield x)`,
	`lambda: (yield x, y)`,
	`lambda: (yield (x, y))`,
	`lambda: (yield from x)`,
	`lambda: (yield from (x, y))`,
	`lambda: (yield lambda: 1)`,
	`lambda: ((yield), 1)`,
	`lambda: f((yield))`,
	`lambda: f((yield x))`,
	`lambda: (yield) + 1`,
	`lambda: -(yield)`,
	`lambda: x[(yield)]`,
	`lambda: [(yield)]`,
	`lambda: {(yield): 1}`,
	`lambda: (yield) if x else y`,
	`lambda: (yield from x) + 1`,
	`lambda x: (yield)`,
	`lambda: (y := 1)`,
	`lambda: (y := x + 1)`,
	`lambda: [(y := 1)]`,
	`lambda: f(y := 1)`,
	`lambda: f((y := 1))`,
	`lambda: x[(y := 1)]`,
	`lambda: x[y := 1]`,
	`lambda: x[y := 1, z]`,
	`lambda: ((y := 1),)`,
	`lambda: (y := 1, 2)`,
	`lambda: {(y := 1)}`,
	`lambda: {(y := 1): 2}`,
	`lambda: (y := (z := 1))`,
	`lambda: (y := lambda: 1)`,
	`lambda: (y := x if z else w)`,
	`lambda: (y := -x)`,
	`lambda: (y := x.z)`,
	`lambda: (y := [1])`,
	`lambda: f(y := 1, z=2)`,
	`lambda: (y := 1) + 2`,
	`(lambda: 1)`,
	`(lambda: 1, 2)`,
	`[lambda: 1]`,
	`{lambda: 1}`,
	`{1: lambda: 2}`,
	`{(lambda: 1): 2}`,
	`x[lambda: 1]`,
	`lambda x, *, y=1, **kw: (x, y, kw)`,
	`lambda a, b=2, /, c=3, *d, e, f=6, **g: 0`,
	`lambda a, /, b, *, c: 0`,
	`lambda a=1, /, *, c: 0`,
	// List, tuple, dict and set displays.
	`[]`,
	`[1]`,
	`[1, 2]`,
	`[*a]`,
	`[*a, *b]`,
	`[1, *a]`,
	`[[1], [2]]`,
	`[(1, 2)]`,
	`[x, (y, z)]`,
	`[x if y else z]`,
	`[lambda: 1, 2]`,
	`()`,
	`(1,)`,
	`(1, 2)`,
	`((1, 2), 3)`,
	`(1, (2, 3))`,
	`((1,),)`,
	`(*a,)`,
	`(*a, b)`,
	`(a, *b)`,
	`((),)`,
	`((), ())`,
	`(x if y else z,)`,
	`(not x, y)`,
	`{}`,
	`{1: 2}`,
	`{1: 2, 3: 4}`,
	`{**a}`,
	`{**a, **b}`,
	`{1: 2, **a}`,
	`{**a, 1: 2}`,
	`{**(a or b)}`,
	`{**a.b}`,
	`{**f()}`,
	`{**a | b}`,
	`{**(a if b else c)}`,
	`{**(not a)}`,
	`{**-a}`,
	`{**a[0]}`,
	`{(1, 2): 3}`,
	`{1: (2, 3)}`,
	`{x if y else z: w}`,
	`{x: y if z else w}`,
	`{1}`,
	`{1, 2}`,
	`{*a}`,
	`{*a, *b}`,
	`{*(a or b)}`,
	`{*a | b}`,
	`{*a, 1}`,
	`{(1, 2)}`,
	`{x if y else z}`,
	// Comprehensions, async ones and await inside generator expressions.
	`[x for x in y]`,
	`[x for x in y if z]`,
	`[x for x in y if a if b]`,
	`[x for x in y for z in w]`,
	`[x for x in y if a for z in w if b]`,
	`[(x, y) for x, y in z]`,
	`[x for (x, y) in z]`,
	`[x for x, in z]`,
	`[x for [x, y] in z]`,
	`[x for x.y in z]`,
	`[x for x[0] in z]`,
	`[x for *x, y in z]`,
	`[x for x in (y if z else w)]`,
	`[x for x in (lambda: y)]`,
	`[x for x in y if (lambda: z)]`,
	`[x for x in y if (z if w else v)]`,
	`[x for x in y if not z]`,
	`[x for x in y if z or w]`,
	`[x for x in y or z]`,
	`[x for x in (y, z)]`,
	`[x for x in y if z if w]`,
	`[x if y else z for x in w]`,
	`[lambda: x for x in y]`,
	`[(lambda: x) for x in y]`,
	`[(x, y) for x in z]`,
	`{x for x in y}`,
	`{x for x in y if z}`,
	`{x: y for x in z}`,
	`{x: y for x, y in z}`,
	`{(x, y): z for x in w}`,
	`{x: (y, z) for x in w}`,
	`{x: y if z else w for x in v}`,
	`{x if y else z: w for x in v}`,
	`(x for x in y)`,
	`(x for x in y if z)`,
	`((x, y) for x in z)`,
	`(x for x in y for z in w)`,
	`(x async for x in y)`,
	`(x async for x in y if z)`,
	`(x for x in y async for z in w)`,
	`(x async for x in y async for z in w)`,
	`(await x for x in y)`,
	`(await x ** 2 for x in y)`,
	`(-await x for x in y)`,
	`((await x).a for x in y)`,
	`(await x.a for x in y)`,
	`(await x[0] for x in y)`,
	`(await x() for x in y)`,
	`(await (await x) for x in y)`,
	`(await (x + 1) for x in y)`,
	`(await (lambda: 1) for x in y)`,
	`(await (x if y else z) for x in w)`,
	`(await (-x) for x in y)`,
	`(await x ** await y for x in z)`,
	`((await x) ** 2 for x in y)`,
	`(await (x ** 2) for x in y)`,
	`(x async for x in y if await x)`,
	`([w async for w in y] for y in z)`,
	`({w async for w in y} for y in z)`,
	`({w: v async for w in y} for y in z)`,
	`((w async for w in y) for y in z)`,
	`(await x async for x in y)`,
	`[(y := 1) for z in w]`,
	`[y := 1 for z in w]`,
	`[x for x in y if (z := x)]`,
	`(x for x in y if (z := x))`,
	`{(y := 1) for z in w}`,
	`{(y := 1): (z := 2) for w in v}`,
	// f-strings: conversions, =, format specs (nested), quotes of every kind.
	`f''`,
	`f'abc'`,
	`f"{x}"`,
	`f'{x}'`,
	`f'{x!r}'`,
	`f'{x!s}'`,
	`f'{x!a}'`,
	`f'{x=}'`,
	`f'{x = }'`,
	`f'{x=!s}'`,
	`f'{x=!r:>10}'`,
	`f'{x=:>10}'`,
	`f'{x:>10}'`,
	`f'{x:{y}}'`,
	`f'{x:{y}.{z}}'`,
	`f'{x!r:>{w}}'`,
	`f'{x:{y!r}}'`,
	`f'{x:{y:{z}}}'`,
	`f'{x:a{{b}}c}'`,
	`f'{x:}'`,
	`f'{x!r:}'`,
	`f'{x:=10}'`,
	`f'{x  =  }'`,
	`f'{3.14:.2f}'`,
	`f'{x:%Y-%m-%d}'`,
	`f'{x!r:^{w}.{p}}'`,
	`f'{x:{"a"}}'`,
	`f'{x:{y}{z}}'`,
	`f'{x:a{y}b}'`,
	`f'{  x  }'`,
	`f'a{{b}}c'`,
	`f'{{}}'`,
	`f'{{{x}}}'`,
	`f'{x}{y}'`,
	`f'a{x}b{y}c'`,
	`f'{x}' 'y'`,
	`'y' f'{x}'`,
	`f'{x}' f'{y}'`,
	`f'{"a"}'`,
	`f"{'a'}"`,
	`f'{x}\''`,
	`f"{x}\""`,
	`f'''{x}'"'''`,
	`f"""{'a"b'}"""`,
	`f'\n{x}'`,
	`f'\\{x}'`,
	`f'{x}\\'`,
	`f'\x00{x}'`,
	`f'é{x}'`,
	`f'\ud800{x}'`,
	`f'{x:\x7f}'`,
	`f'{ {1: 2}[1] }'`,
	`f'{ {1, 2} }'`,
	`f'{x, y}'`,
	`f'{*a, b}'`,
	`f'{(lambda: 1)}'`,
	`f'{(lambda x: x)(1)}'`,
	`f'{x if y else z}'`,
	`f'{(x, y)}'`,
	`f'{x:{{}}}'`,
	`f'{f"{x}"}'`,
	`f'{f"{x!r}"!r}'`,
	`f"{f'{x}'}"`,
	`f'{t"{x}"}'`,
	`f'{x}' + 'y'`,
	`f'{x}'.join(y)`,
	`f'{1}'`,
	`f'{"{"}'`,
	`f'{"}"}'`,
	`f"{'''x'''}"`,
	`f'{x!r}' f'{y!s}'`,
	`f'{x}' 'a{b}' f'{y}'`,
	`f'{x["a"]}'`,
	`f'{x[0]:{y}}'`,
	`f'{x.y!r}'`,
	`f'{-x}'`,
	`f'{x + y = }'`,
	`f'{not x}'`,
	`f'{x or y}'`,
	`f'{x < y}'`,
	`f'{[x for x in y]}'`,
	`f'{x:{"}"}}'`,
	`f'{x!r:{y!s:{z}}}'`,
	`f'{"a" "b"}'`,
	`f'{b"x"}'`,
	`f'{1e309}'`,
	`f'{1j}'`,
	`f'{...}'`,
	`f'{None}'`,
	`f'{x:\N{BULLET}}'`,
	`f'\N{BULLET}{x}'`,
	`F'{x}'`,
	`rf'\d{x}'`,
	`fr'{x}\n'`,
	`RF'{x}'`,
	`f'{x}' "'" '"'`,
	// t-strings: the interpolations keep their source text.
	`t''`,
	`t'abc'`,
	`t'{x}'`,
	`t'{x!r}'`,
	`t'{x!s}'`,
	`t'{x!a}'`,
	`t'{x=}'`,
	`t'{x = }'`,
	`t'{ x }'`,
	`t'{ x = }'`,
	`t'{x:>10}'`,
	`t'{x:{y}}'`,
	`t'{x!r:>{w}}'`,
	`t'{x}{y}'`,
	`t'a{x}b'`,
	`t'a{{b}}c'`,
	`t'{x}' t'{y}'`,
	`t'{x}' t'y'`,
	`t'{ {1: 2}[1] }'`,
	`t'{x, y}'`,
	`t'{(lambda: 1)}'`,
	`t'{f"{x}"}'`,
	`t'{x}'.strings`,
	`t'{x:{y!r:{z}}}'`,
	`t'{  x  }'`,
	`t'{x:=10}'`,
	`t'\n{x}'`,
	`t'é{x}'`,
	`t'{x}\\'`,
	`t"{'a'}"`,
	`t'{"a"}'`,
	`t"""{'a"b'}"""`,
	`t'{1}'`,
	`t'{x!r:}'`,
	`t'{x:}'`,
	`t'{x  =  }'`,
	`t'{x:{"a"}}'`,
	`t'{x["a"]}'`,
	`t'{x + y = }'`,
	`t'{t"{x}"}'`,
	`rt'\d{x}'`,
	`tr'{x}\n'`,
	`T'{x}'`,
	`t'{x:\x7f}'`,
	// Attribute access on constants and parenthesized expressions.
	`x.real`,
	`(x).real`,
	`1 .real`,
	`(1).real`,
	`0 .real`,
	`0x10 .real`,
	`1_000 .real`,
	`(-1).real`,
	`(1 + 2).real`,
	`1.0.real`,
	`1.5.hex()`,
	`1e309.real`,
	`1e400.real`,
	`True.real`,
	`None.__class__`,
	`'a'.join`,
	`"a".join(b)`,
	`b'a'.decode`,
	`(1j).real`,
	`1e309j.real`,
	`(...).__class__`,
	`....__class__`,
	`(x, y).count`,
	`(x,).count`,
	`().count`,
	`[x].count`,
	`{x}.add`,
	`{1: 2}.get`,
	`f().x`,
	`x[0].y`,
	`(x if y else z).w`,
	`(lambda: 1).__code__`,
	`(not x).y`,
	`(x < y).z`,
	`(x + y).z`,
	`(x and y).z`,
	`(-x).y`,
	`(~x).y`,
	`(x ** y).z`,
	`(await x for x in y).z`,
	`f(x for x in y).z`,
	// Identifiers, normalized to NFKC by the parser.
	`ｘ`,
	`f(ｘ=1)`,
	`ﬁ`,
	`lambda ｘ: ｘ`,
	`x.ｙ`,
	`ℌ`,
	`x[ℌ]`,
	`f(ℌ=1)`,
	`café`,
	`naïve.attr`,
	`Σ`,

	// The annotations of CPython's own tests (AnnotationsFutureTestCase in
	// Lib/test/test_future_stmt/test_future.py) that the lines above lack.
	`'some_string'`,
	`u'some_string'`,
	`b'\xa3'`,
	`Name`,
	`True or False`,
	`True or False or None`,
	`True and False`,
	`True and False and None`,
	`Name1 and Name2 or Name3`,
	`Name1 and (Name2 or Name3)`,
	`Name1 or Name2 and Name3`,
	`(Name1 or Name2) and Name3`,
	`Name1 and Name2 or Name3 and Name4`,
	`Name1 or Name2 and Name3 or Name4`,
	`a + b + (c + d)`,
	`a * b * (c * d)`,
	`(a ** b) ** c ** d`,
	`v1 << 2`,
	`1 >> v2`,
	`1 % finished`,
	`1 + v2 - v3 * 4 ^ 5 ** v6 / 7 // 8`,
	`not great`,
	`not not great`,
	`~great`,
	`+value`,
	`++value`,
	`~int and not v1 ^ 123 + v2 | True`,
	`a + (not b)`,
	`lambda: None`,
	`lambda arg: None`,
	`lambda a=True: a`,
	`lambda a, b, c=True: a`,
	`lambda a, b, c=True, *, d=1 << v2, e='str': a`,
	`lambda a, b, c=True, *vararg, d, e='str', **kwargs: a + b`,
	`lambda a, /, b, c=True, *vararg, d, e='str', **kwargs: a + b`,
	`lambda x=1, /: x`,
	`lambda x, /, y: x + y`,
	`lambda x=1, /, y=2: x + y`,
	`lambda x, /, y=1: x + y`,
	`lambda x, /, y=1, *, z=3: x + y + z`,
	`lambda x=1, /, y=2, *, z=3: x + y + z`,
	`lambda x=1, /, y=2, *, z: x + y + z`,
	`lambda x=1, y=2, z=3, /, w=4, *, l, l2: x + y + z + w + l + l2`,
	`lambda x=1, y=2, z=3, /, w=4, *, l, l2, **kwargs: x + y + z + w + l + l2`,
	`lambda x, /, y=1, *, z: x + y + z`,
	`lambda x: lambda y: x + y`,
	`1 if True else 2`,
	`str or None if int or True else str or bytes or None`,
	`str or None if (1 if True else 2) else str or bytes or None`,
	`0 if not x else 1 if x > 0 else -1`,
	`(1 if x > 0 else -1) if x else 0`,
	`{'2.7': dead, '3.7': long_live or die_hard}`,
	`{'2.7': dead, '3.7': long_live or die_hard, **{'3.6': verygood}}`,
	`{**a, **b, **c}`,
	`{'2.7', '3.6', '3.7', '3.8', '3.9', '4.0' if gilectomy else '3.10'}`,
	`{*a, *b, *c}`,
	`({'a': 'b'}, True or False, +value, 'string', b'bytes') or None`,
	`(a,)`,
	`(a, b)`,
	`(a, b, c)`,
	`(*a, *b, *c)`,
	`[1, 2, 3, 4, 5, 6, 7, 8, 9, 10 or A, 11 or B, 12 or C]`,
	`[*a, *b, *c]`,
	`{i for i in (1, 2, 3)}`,
	`{i ** 2 for i in (1, 2, 3)}`,
	`{i ** 2 for i, _ in ((1, 'a'), (2, 'b'), (3, 'c'))}`,
	`{i ** 2 + j for i in (1, 2, 3) for j in (1, 2, 3)}`,
	`[i for i in (1, 2, 3)]`,
	`[i ** 2 for i in (1, 2, 3)]`,
	`[i ** 2 for i, _ in ((1, 'a'), (2, 'b'), (3, 'c'))]`,
	`[i ** 2 + j for i in (1, 2, 3) for j in (1, 2, 3)]`,
	`(i for i in (1, 2, 3))`,
	`(i ** 2 for i in (1, 2, 3))`,
	`(i ** 2 for i, _ in ((1, 'a'), (2, 'b'), (3, 'c')))`,
	`(i ** 2 + j for i in (1, 2, 3) for j in (1, 2, 3))`,
	`{i: 0 for i in (1, 2, 3)}`,
	`{i: j for i, j in ((1, 'a'), (2, 'b'), (3, 'c'))}`,
	`[(x, y) for x, y in (a, b)]`,
	`[(x,) for x, in (a,)]`,
	`Python3 > Python2 > COBOL`,
	`Life is Life`,
	`call()`,
	`call(arg)`,
	`call(kwarg='hey')`,
	`call(arg, kwarg='hey')`,
	`call(arg, *args, another, kwarg='hey')`,
	`call(arg, another, kwarg='hey', **kwargs, kwarg2='ho')`,
	`lukasz.langa.pl`,
	`call.me(maybe)`,
	`list[str]`,
	`set[str,]`,
	`tuple[str, ...]`,
	`tuple[str, *types]`,
	`tuple[str, int, (str, int)]`,
	`tuple[*int, str, str, (str, int)]`,
	`tuple[str, int, float, dict[str, int]]`,
	`slice[0]`,
	`slice[0:1]`,
	`slice[0:1:2]`,
	`slice[:]`,
	`slice[:-1]`,
	`slice[1:]`,
	`slice[::-1]`,
	`slice[:,]`,
	`slice[1:2,]`,
	`slice[1:2:3,]`,
	`slice[1:2, 1]`,
	`slice[1:2, 2, 3]`,
	`slice[()]`,
	`slice[*Ts,]`,
	`slice[1, *Ts]`,
	`slice[*Ts, 2]`,
	`slice[1, *Ts, 2]`,
	`slice[*Ts, *Ts]`,
	`slice[1, *Ts, *Ts]`,
	`slice[*Ts, 1, *Ts]`,
	`slice[*Ts, *Ts, 1]`,
	`slice[1, *Ts, *Ts, 2]`,
	`slice[1:2, *Ts]`,
	`slice[*Ts, 1:2]`,
	`slice[1:2, *Ts, 3:4]`,
	`slice[a, b:c, d:e:f]`,
	`slice[(x for x in a)]`,
	`str or None if sys.version_info[0] > (3,) else str or bytes or None`,
	`f'f-string without formatted values is just a string'`,
	`f'{{NOT a formatted value}}'`,
	`f'some f-string with {a} {few():.2f} {formatted.values!r}'`,
	`f"{f'{nested} inner'} outer"`,
	`f'space between opening braces: { {a for a in (1, 2, 3)}}'`,
	`f'{(lambda x: x)}'`,
	`f'{(None if a else lambda x: x)}'`,
	`[x for x in (a if b else c)]`,
	`[x for x in a if (b if c else d)]`,
	`f(x for x in a)`,
	`f(1, (x for x in a))`,
	`f((x for x in a), 2)`,
	`(((a)))`,
	`(((a, b)))`,
	`1 + 2 + 3`,
	`t'{a    +  b}'`,
	`t'{a!s}'`,
	`t'{a:b}'`,
	`t'{a:b=}'`,
	`f'{x=!r}'`,
	`f'{x=:}'`,
	`f'{x=:.2f}'`,
	`f'{x=!a}'`,
	`f'{x=!s:*^20}'`,
	`1e1000`,
	`1e1000j`,
	`-1e1000`,
	`3+1e1000j`,
	`(1e1000, 1e1000j)`,
	`'inf'`,
	`('inf', 1e1000, 'infxxx', 1e1000j)`,
	`(1e1000, (1e1000j,))`,

	// Expressions over several lines, and whitespace inside them.
	"f'''{\nx\n}'''",
	"t'''{\nx\n}'''",
	"t\"\"\"{\ny = }\"\"\"",
	"f\"\"\"{\ny = }\"\"\"",
	"(x +\n y)",
	"[\n1,\n2,\n]",
	"('a'\n 'b')",
	"x[\n1:2\n]",
	"f'''{x:\n>10}'''",
	"t'''{x:\n>10}'''",
	"x\t+\ty",
	"(x  # c\n + y)",
	"t'{\tx}'",
	"t'{x\x0c}'",
	"t'{\x0cx}'",
	"f'''{x!r:\n}'''",
	"t'''{x=\n}'''",
	"t'''{\nx\n=\n}'''",
	"f'''{\nx\n=\n}'''",
	"t'{x = !r}'",
	"t'{x=:>{y}}'",
	"t'''{\n  x  # comment\n}'''",
	"f'''{\n  x  # comment\n}'''",
}

// specialSignatures has annotations of every kind of parameter, of async
// functions, methods and nested classes, with the expression of each.
const specialSignatures = `def g1(a: int, /, b: str = 1, *args: *Ts, c: list[int], d: 'x' = 2, **kw: dict[str, int]) -> None: pass
def g2(*args: *tuple[int, ...]) -> tuple[*Ts]: pass
def g3(*args: *Ts): pass
async def g4(a: (await x for x in y)) -> (x async for x in y): pass
class G5:
    def m(self, /, a: 'A', *, b: "B" = 1, **k: f'{x}') -> f"{x!r:{y}}": pass
    class Inner:
        i: list[Inner]
        async def n(self, *a: *Ts) -> Inner: pass
`

var specialSignaturePaths = []annotationPath{
	{"g1.__annotations__['a']", "int"},
	{"g1.__annotations__['b']", "str"},
	{"g1.__annotations__['args']", "*Ts"},
	{"g1.__annotations__['c']", "list[int]"},
	{"g1.__annotations__['d']", "'x'"},
	{"g1.__annotations__['kw']", "dict[str, int]"},
	{"g1.__annotations__['return']", "None"},
	{"g2.__annotations__['args']", "*tuple[int, ...]"},
	{"g2.__annotations__['return']", "tuple[*Ts]"},
	{"g3.__annotations__['args']", "*Ts"},
	{"g4.__annotations__['a']", "(await x for x in y)"},
	{"g4.__annotations__['return']", "(x async for x in y)"},
	{"G5.m.__annotations__['a']", "'A'"},
	{"G5.m.__annotations__['b']", `"B"`},
	{"G5.m.__annotations__['k']", "f'{x}'"},
	{"G5.m.__annotations__['return']", `f"{x!r:{y}}"`},
	{"G5.Inner.__annotations__['i']", "list[Inner]"},
	{"G5.Inner.n.__annotations__['a']", "*Ts"},
	{"G5.Inner.n.__annotations__['return']", "Inner"},
}

// annotationPath is a Python expression that reads the string of one
// annotation once the module has run, with the annotation's source.
type annotationPath struct {
	path, expr string
}

// unparseNotInClass holds the expressions of the corpus that CPython's
// symtable rejects in a class body ("assignment expression within a
// comprehension cannot be used in a class body"), so annotationModule
// leaves them out of its classes.
var unparseNotInClass = map[string]bool{
	`[(y := 1) for z in w]`:           true,
	`[y := 1 for z in w]`:             true,
	`[x for x in y if (z := x)]`:      true,
	`(x for x in y if (z := x))`:      true,
	`{(y := 1) for z in w}`:           true,
	`{(y := 1): (z := 2) for w in v}`: true,
}

// annotationModule returns a module with future annotations that annotates
// a variable, a parameter and a return value with each expression, in the
// module and in a class, and the paths of those annotations.
func annotationModule(exprs []string) (string, []annotationPath) {
	var b strings.Builder
	var paths []annotationPath
	b.WriteString("from __future__ import annotations\n")
	for i, e := range exprs {
		fmt.Fprintf(&b, "v%d: %s\n", i, e)
		fmt.Fprintf(&b, "def f%d(p: %s) -> %s: pass\n", i, e, e)
		paths = append(paths,
			annotationPath{fmt.Sprintf("__annotations__['v%d']", i), e},
			annotationPath{fmt.Sprintf("f%d.__annotations__['p']", i), e},
			annotationPath{fmt.Sprintf("f%d.__annotations__['return']", i), e})
		if unparseNotInClass[e] {
			continue
		}
		fmt.Fprintf(&b, "class C%d:\n    c: %s\n    def m(self, p: %s) -> %s: pass\n", i, e, e, e)
		paths = append(paths,
			annotationPath{fmt.Sprintf("C%d.__annotations__['c']", i), e},
			annotationPath{fmt.Sprintf("C%d.m.__annotations__['p']", i), e},
			annotationPath{fmt.Sprintf("C%d.m.__annotations__['return']", i), e})
	}
	b.WriteString(specialSignatures)
	paths = append(paths, specialSignaturePaths...)
	return b.String(), paths
}

// annotationNodes returns the annotations of the module by their paths
// (see annotationPath), in a module, its classes and their functions.
func annotationNodes(mod ast.ModTy) map[string]ast.ExprTy {
	nodes := map[string]ast.ExprTy{}
	var walk func(prefix string, body []ast.StmtTy)
	function := func(prefix string, args *ast.Arguments, returns ast.ExprTy) {
		add := func(a *ast.Arg) {
			if a != nil && a.Annotation != nil {
				nodes[fmt.Sprintf("%s__annotations__['%s']", prefix, a.Arg)] = a.Annotation
			}
		}
		for _, a := range args.Posonlyargs {
			add(a)
		}
		for _, a := range args.Args {
			add(a)
		}
		add(args.Vararg)
		for _, a := range args.Kwonlyargs {
			add(a)
		}
		add(args.Kwarg)
		if returns != nil {
			nodes[prefix+"__annotations__['return']"] = returns
		}
	}
	walk = func(prefix string, body []ast.StmtTy) {
		for _, st := range body {
			switch x := st.(type) {
			case *ast.AnnAssign:
				if n, ok := x.Target.(*ast.Name); ok && x.Simple != 0 {
					nodes[fmt.Sprintf("%s__annotations__['%s']", prefix, n.Id)] = x.Annotation
				}
			case *ast.FunctionDef:
				function(prefix+x.Name+".", x.Args, x.Returns)
			case *ast.AsyncFunctionDef:
				function(prefix+x.Name+".", x.Args, x.Returns)
			case *ast.ClassDef:
				walk(prefix+x.Name+".", x.Body)
			}
		}
	}
	walk("", mod.(*ast.Module).Body)
	return nodes
}

// annotationsOracle runs a module in CPython and writes the repr of the
// value of each path, or the exception that compiling or running raised.
const annotationsOracle = `
import json, sys
req = json.loads(sys.stdin.readline())
out = {}
try:
    ns = {"__name__": "annotations_oracle"}
    exec(compile(bytes.fromhex(req["source"]), "<annotations>", "exec", dont_inherit=True), ns)
    out["reprs"] = [repr(eval(p, ns)) for p in req["paths"]]
except BaseException as e:
    out["error"] = [type(e).__name__, str(e)]
sys.stdout.write(json.dumps(out) + "\n")
`

type annotationsReply struct {
	Reprs []string `json:"reprs"`
	Error []string `json:"error"`
}

func runAnnotationsOracleWith(t *testing.T, use315 bool, src string, paths []annotationPath) *annotationsReply {
	t.Helper()
	ps := make([]string, len(paths))
	for i, p := range paths {
		ps[i] = p.path
	}
	req, err := json.Marshal(map[string]any{"source": hex.EncodeToString([]byte(src)), "paths": ps})
	if err != nil {
		t.Fatal(err)
	}
	var cmd *exec.Cmd
	if use315 {
		cmd = cpytest.Command315(t, "-c", annotationsOracle)
	} else {
		cmd = cpytest.Command(t, "-c", annotationsOracle)
	}
	cmd.Stdin = bytes.NewReader(append(req, '\n'))
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("CPython: %v", err)
	}
	var r annotationsReply
	if err := json.Unmarshal(bytes.TrimSpace(out), &r); err != nil {
		t.Fatalf("CPython's reply: %v: %q", err, out)
	}
	if r.Error == nil && len(r.Reprs) != len(paths) {
		t.Fatalf("CPython gave %d strings for %d annotations", len(r.Reprs), len(paths))
	}
	return &r
}

func runAnnotationsOracle(t *testing.T, src string, paths []annotationPath) *annotationsReply {
	t.Helper()
	return runAnnotationsOracleWith(t, false, src, paths)
}

func runAnnotationsOracle315(t *testing.T, src string, paths []annotationPath) *annotationsReply {
	t.Helper()
	return runAnnotationsOracleWith(t, true, src, paths)
}

func parseWithOrochi(t *testing.T, src string) ast.ModTy {
	t.Helper()
	mod, ex := parser.ParseString([]byte(src), "<annotations>", parser.Py_file_input, nil, nil)
	if ex != nil {
		t.Fatalf("orochi's parser: %s: %s", ex.Type, ex.Msg)
	}
	return mod
}

// strConstants adds the str constants of co and of the code objects nested
// in it to set.
func strConstants(co *bytecode.Code, set map[string]bool) {
	for _, c := range co.Consts {
		switch c.Kind {
		case bytecode.ConstStr:
			set[c.Str] = true
		case bytecode.ConstCode:
			strConstants(c.Code, set)
		}
	}
}

// TestExprAsUnicodeOracle compares the annotation strings of
// _PyAST_ExprAsUnicode with CPython's for the corpus, unparsing both the
// tree of orochi's parser and CPython's own tree (so that a difference of
// the parser and one of the unparser tell themselves apart), and checks
// that the compiled module holds each string as a constant
// (codegen_visit_annexpr).
func TestExprAsUnicodeOracle(t *testing.T) {
	src, paths := annotationModule(unparseCorpus)
	reply := runAnnotationsOracle(t, src, paths)
	if reply.Error != nil {
		t.Fatalf("CPython rejects the module: %s: %s", reply.Error[0], reply.Error[1])
	}
	var reply315 *annotationsReply
	reply315Once := func() *annotationsReply {
		if reply315 == nil {
			reply315 = runAnnotationsOracle315(t, src, paths)
		}
		return reply315
	}
	mod := parseWithOrochi(t, src)
	trees := []struct {
		name  string
		nodes map[string]ast.ExprTy
	}{
		{"orochi's tree", annotationNodes(mod)},
		{"CPython's tree", annotationNodes(parseWithCPython(t, src, "exec"))},
	}
	got := make([]string, len(paths))
	for _, tree := range trees {
		if len(tree.nodes) != len(paths) {
			t.Errorf("%s has %d annotations, not %d", tree.name, len(tree.nodes), len(paths))
		}
		for i, p := range paths {
			e, ok := tree.nodes[p.path]
			if !ok {
				t.Errorf("%s has no annotation %s", tree.name, p.path)
				continue
			}
			s, ex := _PyAST_ExprAsUnicode(e)
			if ex != nil {
				t.Errorf("%s: %s\n  expression: %s\n  CPython:    %s\n  orochi:    %s: %s",
					tree.name, p.path, p.expr, reply.Reprs[i], ex.Type, ex.Msg)
				continue
			}
			if r := ast.ReprStr(s); r != reply.Reprs[i] {
				matched315 := false
				if tree.name == "orochi's tree" {
					if r315 := reply315Once(); r315.Error == nil && r == r315.Reprs[i] {
						matched315 = true
					}
				}
				if !matched315 {
					t.Errorf("%s: %s\n  expression: %s\n  CPython:    %s\n  orochi:    %s",
						tree.name, p.path, p.expr, reply.Reprs[i], r)
				}
			}
			if tree.name == "orochi's tree" {
				got[i] = s
			}
		}
	}
	co, ex := Compile(mod, "<annotations>", "exec", nil, 0, []byte(src), nil)
	if ex != nil {
		t.Fatalf("compile: %s: %s", ex.Type, ex.Msg)
	}
	if err := bytecode.Validate(co); err != nil {
		t.Fatal(err)
	}
	consts := map[string]bool{}
	strConstants(co, consts)
	for i, p := range paths {
		if s := got[i]; s != "" && !consts[s] {
			t.Errorf("%s: no constant %s in the compiled code\n  expression: %s\n  CPython:    %s",
				p.path, ast.ReprStr(s), p.expr, reply.Reprs[i])
		}
	}
	t.Logf("%d annotations of %d expressions", len(paths), len(unparseCorpus))
}

// TestExprAsUnicodeIntLimitOracle checks the limit of the decimal digits of
// an int's repr (sys.int_info.default_max_str_digits) through the compiler:
// a hexadecimal literal is not limited by the parser, its repr is.
func TestExprAsUnicodeIntLimitOracle(t *testing.T) {
	for _, n := range []int{3571, 3572} { // 4300 and 4302 decimal digits
		src := "from __future__ import annotations\nx: 0x" + strings.Repeat("f", n) + "\n"
		paths := []annotationPath{{"__annotations__['x']", fmt.Sprintf("0x(%d times f)", n)}}
		reply := runAnnotationsOracle(t, src, paths)
		mod := parseWithOrochi(t, src)
		co, ex := Compile(mod, "<annotations>", "exec", nil, 0, []byte(src), nil)
		switch {
		case reply.Error != nil && ex == nil:
			t.Errorf("%s: CPython raises %s: %s; orochi compiles", paths[0].expr, reply.Error[0], reply.Error[1])
		case reply.Error != nil:
			if ex.Type != reply.Error[0] || ex.Msg != reply.Error[1] {
				t.Errorf("%s: CPython raises %s: %s; orochi %s: %s", paths[0].expr, reply.Error[0], reply.Error[1], ex.Type, ex.Msg)
			}
		case ex != nil:
			t.Errorf("%s: CPython compiles; orochi raises %s: %s", paths[0].expr, ex.Type, ex.Msg)
		default:
			s, ex := _PyAST_ExprAsUnicode(annotationNodes(mod)[paths[0].path])
			if ex != nil || ast.ReprStr(s) != reply.Reprs[0] {
				t.Errorf("%s: the strings differ (orochi: %v)", paths[0].expr, ex)
			}
			consts := map[string]bool{}
			strConstants(co, consts)
			if !consts[s] {
				t.Errorf("%s: the string is not a constant of the compiled code", paths[0].expr)
			}
		}
	}
}

// builtASTOracle compiles, for each case, a module whose annotation is the
// tree that the case's Python expression builds with the ast module, as
// compile() accepts trees that the parser never makes, and writes the repr
// of the annotation's string or the exception (with its __cause__).
const builtASTOracle = `
import ast, json, sys
req = json.loads(sys.stdin.readline())
out = []
for case in req["cases"]:
    tree = ast.parse("from __future__ import annotations\nx: 1\n")
    try:
        tree.body[1].annotation = eval(case, {"ast": ast})
        ast.fix_missing_locations(tree)
        ns = {}
        exec(compile(tree, "<ast>", "exec", dont_inherit=True), ns)
        out.append({"repr": repr(ns["__annotations__"]["x"])})
    except BaseException as e:
        c = e.__cause__
        out.append({"error": [type(e).__name__, str(e)],
                    "cause": None if c is None else [type(c).__name__, str(c)]})
sys.stdout.write(json.dumps(out) + "\n")
`

func uName(id string) ast.ExprTy { return &ast.Name{Id: id, Ctx: ast.Load} }

func uConst(v ast.ConstantValue) ast.ExprTy { return &ast.Constant{Value: v} }

func uKind(v ast.ConstantValue, kind string) ast.ExprTy { return &ast.Constant{Value: v, Kind: &kind} }

func uInt(x int64) *big.Int { return big.NewInt(x) }

// uPow10 returns 10**n + add.
func uPow10(n, add int64) *big.Int {
	z := new(big.Int).Exp(big.NewInt(10), big.NewInt(n), nil)
	return z.Add(z, big.NewInt(add))
}

// TestExprAsUnicodeBuiltASTOracle compares _PyAST_ExprAsUnicode with
// CPython for trees built by hand: constants the parser never makes
// (tuples, frozensets, negative numbers, nan, kinds on any constant),
// f-string and t-string parts of the wrong kind, and the errors C raises.
func TestExprAsUnicodeBuiltASTOracle(t *testing.T) {
	inf := math.Inf(1)
	cases := []struct {
		py string
		e  ast.ExprTy
		// departure is set where orochi raises the __cause__ of CPython's
		// SystemError (see append_interpolation_str).
		departure bool
	}{
		{py: `ast.Constant((1, 2.5, float('inf'), 1e309j, 's', (3,), ()))`,
			e: uConst(ast.ConstTuple{uInt(1), 2.5, inf, complex(0, inf), ast.Str("s"), ast.ConstTuple{uInt(3)}, ast.ConstTuple{}})},
		{py: `ast.Constant((1,))`, e: uConst(ast.ConstTuple{uInt(1)})},
		{py: `ast.Constant(())`, e: uConst(ast.ConstTuple{})},
		{py: `ast.Constant((None, True, ..., b'a', 'b'))`,
			e: uConst(ast.ConstTuple{ast.None, true, ast.Ellipsis, ast.Bytes("a"), ast.Str("b")})},
		{py: `ast.Constant(('inf', 1e309))`, e: uConst(ast.ConstTuple{ast.Str("inf"), inf})},
		{py: `ast.Constant(frozenset({1}))`, e: uConst(ast.ConstFrozenSet{uInt(1)})},
		{py: `ast.Constant(frozenset())`, e: uConst(ast.ConstFrozenSet{})},
		{py: `ast.Constant(frozenset({float('inf')}))`, e: uConst(ast.ConstFrozenSet{inf})},
		{py: `ast.Constant(complex(float('inf'), float('nan')))`, e: uConst(complex(inf, math.NaN()))},
		{py: `ast.Constant(complex(float('nan'), float('inf')))`, e: uConst(complex(math.NaN(), inf))},
		{py: `ast.Constant(complex(-float('inf'), 0.0))`, e: uConst(complex(-inf, 0))},
		{py: `ast.Constant(complex(0.0, -float('inf')))`, e: uConst(complex(0, -inf))},
		{py: `ast.Constant(complex(-0.0, 1.0))`, e: uConst(complex(math.Copysign(0, -1), 1))},
		{py: `ast.Constant(float('-inf'))`, e: uConst(-inf)},
		{py: `ast.Constant(float('nan'))`, e: uConst(math.NaN())},
		{py: `ast.Constant(-0.0)`, e: uConst(math.Copysign(0, -1))},
		{py: `ast.Constant(-5)`, e: uConst(uInt(-5))},
		{py: `ast.Constant(True)`, e: uConst(true)},
		{py: `ast.Constant(5, kind='u')`, e: uKind(uInt(5), "u")},
		{py: `ast.Constant(..., kind='u')`, e: uKind(ast.Ellipsis, "u")},
		{py: `ast.Constant(None, kind='u')`, e: uKind(ast.None, "u")},
		{py: `ast.Constant('x', kind='u')`, e: uKind(ast.Str("x"), "u")},
		{py: `ast.Constant(b'x', kind='u')`, e: uKind(ast.Bytes("x"), "u")},
		{py: `ast.Constant(1e309, kind='u')`, e: uKind(inf, "u")},
		{py: `ast.Attribute(ast.Constant(-5), 'real')`, e: &ast.Attribute{Value: uConst(uInt(-5)), Attr: "real", Ctx: ast.Load}},
		{py: `ast.Attribute(ast.Constant(True), 'real')`, e: &ast.Attribute{Value: uConst(true), Attr: "real", Ctx: ast.Load}},
		{py: `ast.Attribute(ast.Constant(1.5), 'real')`, e: &ast.Attribute{Value: uConst(1.5), Attr: "real", Ctx: ast.Load}},
		{py: `ast.Attribute(ast.Constant((1,)), 'count')`, e: &ast.Attribute{Value: uConst(ast.ConstTuple{uInt(1)}), Attr: "count", Ctx: ast.Load}},
		{py: `ast.Attribute(ast.Attribute(ast.Constant(1), 'a'), 'b')`,
			e: &ast.Attribute{Value: &ast.Attribute{Value: uConst(uInt(1)), Attr: "a", Ctx: ast.Load}, Attr: "b", Ctx: ast.Load}},
		{py: `ast.BinOp(ast.Constant(-1), ast.Pow(), ast.Constant(2))`,
			e: &ast.BinOp{Left: uConst(uInt(-1)), Op: ast.Pow, Right: uConst(uInt(2))}},
		{py: `ast.UnaryOp(ast.USub(), ast.Constant(-1))`, e: &ast.UnaryOp{Op: ast.USub, Operand: uConst(uInt(-1))}},
		{py: `ast.BinOp(ast.Constant(1e309), ast.Add(), ast.Constant(1e309j))`,
			e: &ast.BinOp{Left: uConst(inf), Op: ast.Add, Right: uConst(complex(0, inf))}},
		{py: `ast.Call(ast.Constant(1), [], [])`, e: &ast.Call{Func: uConst(uInt(1))}},
		{py: `ast.Subscript(ast.Constant(1), ast.Constant(2))`, e: &ast.Subscript{Value: uConst(uInt(1)), Slice: uConst(uInt(2)), Ctx: ast.Load}},
		{py: `ast.Subscript(ast.Name('x'), ast.Tuple([]))`, e: &ast.Subscript{Value: uName("x"), Slice: &ast.Tuple{Ctx: ast.Load}, Ctx: ast.Load}},
		{py: `ast.Subscript(ast.Name('x'), ast.Tuple([ast.Name('a')]))`,
			e: &ast.Subscript{Value: uName("x"), Slice: &ast.Tuple{Elts: []ast.ExprTy{uName("a")}, Ctx: ast.Load}, Ctx: ast.Load}},
		{py: `ast.Tuple([])`, e: &ast.Tuple{Ctx: ast.Load}},
		{py: `ast.Tuple([ast.Name('a')])`, e: &ast.Tuple{Elts: []ast.ExprTy{uName("a")}, Ctx: ast.Load}},
		{py: `ast.Dict([None, ast.Constant(1)], [ast.Name('a'), ast.Constant(2)])`,
			e: &ast.Dict{Keys: []ast.ExprTy{nil, uConst(uInt(1))}, Values: []ast.ExprTy{uName("a"), uConst(uInt(2))}}},
		{py: `ast.Slice(ast.Constant(1), ast.Constant(2), None)`, e: &ast.Slice{Lower: uConst(uInt(1)), Upper: uConst(uInt(2))}},
		{py: `ast.Slice()`, e: &ast.Slice{}},
		{py: `ast.Starred(ast.Name('a'))`, e: &ast.Starred{Value: uName("a"), Ctx: ast.Load}},
		{py: `ast.FormattedValue(ast.Name('y'), -1, None)`, e: &ast.FormattedValue{Value: uName("y"), Conversion: -1}},
		{py: `ast.Interpolation(ast.Name('y'), 'y', 114, None)`, e: &ast.Interpolation{Value: uName("y"), Str: ast.Str("y"), Conversion: 'r'}},
		{py: `ast.Lambda(ast.arguments(args=[ast.arg('x', ast.Name('int'))]), ast.Constant(1))`,
			e: &ast.Lambda{Args: &ast.Arguments{Args: []ast.ArgTy{{Arg: "x", Annotation: uName("int")}}}, Body: uConst(uInt(1))}},
		{py: `ast.Lambda(ast.arguments(posonlyargs=[ast.arg('x', ast.Name('int'))], vararg=ast.arg('a', ast.Name('A')), kwonlyargs=[ast.arg('k', None)], kw_defaults=[None], kwarg=ast.arg('kw', ast.Name('K'))), ast.Constant(1))`,
			e: &ast.Lambda{Args: &ast.Arguments{
				Posonlyargs: []ast.ArgTy{{Arg: "x", Annotation: uName("int")}},
				Vararg:      &ast.Arg{Arg: "a", Annotation: uName("A")},
				Kwonlyargs:  []ast.ArgTy{{Arg: "k"}},
				KwDefaults:  []ast.ExprTy{nil},
				Kwarg:       &ast.Arg{Arg: "kw", Annotation: uName("K")},
			}, Body: uConst(uInt(1))}},
		{py: `ast.TemplateStr([ast.Interpolation(ast.Name('y'), '{abc', -1, None)])`,
			e: &ast.TemplateStr{Values: []ast.ExprTy{&ast.Interpolation{Value: uName("y"), Str: ast.Str("{abc"), Conversion: -1}}}},
		{py: `ast.TemplateStr([ast.Interpolation(ast.Name('y'), '', -1, None)])`,
			e: &ast.TemplateStr{Values: []ast.ExprTy{&ast.Interpolation{Value: uName("y"), Str: ast.Str(""), Conversion: -1}}}},
		{py: `ast.TemplateStr([ast.Interpolation(ast.Name('y'), 42, -1, None)])`,
			e:         &ast.TemplateStr{Values: []ast.ExprTy{&ast.Interpolation{Value: uName("y"), Str: uInt(42), Conversion: -1}}},
			departure: true},
		{py: `ast.TemplateStr([ast.Interpolation(ast.Name('y'), b'y', -1, None)])`,
			e:         &ast.TemplateStr{Values: []ast.ExprTy{&ast.Interpolation{Value: uName("y"), Str: ast.Bytes("y"), Conversion: -1}}},
			departure: true},
		{py: `ast.JoinedStr([ast.Constant(1)])`, e: &ast.JoinedStr{Values: []ast.ExprTy{uConst(uInt(1))}}},
		{py: `ast.JoinedStr([ast.Constant(1.5)])`, e: &ast.JoinedStr{Values: []ast.ExprTy{uConst(1.5)}}},
		{py: `ast.JoinedStr([ast.Constant(1j)])`, e: &ast.JoinedStr{Values: []ast.ExprTy{uConst(complex(0, 1))}}},
		{py: `ast.JoinedStr([ast.Constant(True)])`, e: &ast.JoinedStr{Values: []ast.ExprTy{uConst(true)}}},
		{py: `ast.JoinedStr([ast.Constant(None)])`, e: &ast.JoinedStr{Values: []ast.ExprTy{uConst(ast.None)}}},
		{py: `ast.JoinedStr([ast.Constant(...)])`, e: &ast.JoinedStr{Values: []ast.ExprTy{uConst(ast.Ellipsis)}}},
		{py: `ast.JoinedStr([ast.Constant((1,))])`, e: &ast.JoinedStr{Values: []ast.ExprTy{uConst(ast.ConstTuple{uInt(1)})}}},
		{py: `ast.JoinedStr([ast.Constant(frozenset())])`, e: &ast.JoinedStr{Values: []ast.ExprTy{uConst(ast.ConstFrozenSet{})}}},
		{py: `ast.TemplateStr([ast.Constant(b'ab')])`, e: &ast.TemplateStr{Values: []ast.ExprTy{uConst(ast.Bytes("ab"))}}},
		{py: `ast.JoinedStr([ast.FormattedValue(ast.Name('y'), ord('x'), None)])`,
			e: &ast.JoinedStr{Values: []ast.ExprTy{&ast.FormattedValue{Value: uName("y"), Conversion: 'x'}}}},
		{py: `ast.TemplateStr([ast.Interpolation(ast.Name('y'), 'y', ord('x'), None)])`,
			e: &ast.TemplateStr{Values: []ast.ExprTy{&ast.Interpolation{Value: uName("y"), Str: ast.Str("y"), Conversion: 'x'}}}},
		{py: `ast.JoinedStr([ast.FormattedValue(ast.Name('y'), -1, ast.Constant('abc{}'))])`,
			e: &ast.JoinedStr{Values: []ast.ExprTy{&ast.FormattedValue{Value: uName("y"), Conversion: -1, FormatSpec: uConst(ast.Str("abc{}"))}}}},
		{py: `ast.JoinedStr([ast.FormattedValue(ast.Name('y'), -1, ast.Name('q'))])`,
			e: &ast.JoinedStr{Values: []ast.ExprTy{&ast.FormattedValue{Value: uName("y"), Conversion: -1, FormatSpec: uName("q")}}}},
		{py: `ast.JoinedStr([ast.Name('q')])`, e: &ast.JoinedStr{Values: []ast.ExprTy{uName("q")}}},
		{py: `ast.JoinedStr([ast.JoinedStr([ast.Constant('a{')])])`,
			e: &ast.JoinedStr{Values: []ast.ExprTy{&ast.JoinedStr{Values: []ast.ExprTy{uConst(ast.Str("a{"))}}}}},
		{py: `ast.JoinedStr([ast.TemplateStr([ast.Constant('a{')])])`,
			e: &ast.JoinedStr{Values: []ast.ExprTy{&ast.TemplateStr{Values: []ast.ExprTy{uConst(ast.Str("a{"))}}}}},
		{py: `ast.JoinedStr([ast.Interpolation(ast.Name('q'), 'q', -1, None)])`,
			e: &ast.JoinedStr{Values: []ast.ExprTy{&ast.Interpolation{Value: uName("q"), Str: ast.Str("q"), Conversion: -1}}}},
		{py: `ast.TemplateStr([ast.FormattedValue(ast.Name('q'), -1, None)])`,
			e: &ast.TemplateStr{Values: []ast.ExprTy{&ast.FormattedValue{Value: uName("q"), Conversion: -1}}}},
		{py: `ast.JoinedStr([ast.FormattedValue(ast.Name('y'), -1, ast.TemplateStr([ast.Constant('a{')]))])`,
			e: &ast.JoinedStr{Values: []ast.ExprTy{&ast.FormattedValue{Value: uName("y"), Conversion: -1,
				FormatSpec: &ast.TemplateStr{Values: []ast.ExprTy{uConst(ast.Str("a{"))}}}}}},
		{py: `ast.JoinedStr([ast.FormattedValue(ast.Name('y'), -1, ast.JoinedStr([ast.Constant(5)]))])`,
			e: &ast.JoinedStr{Values: []ast.ExprTy{&ast.FormattedValue{Value: uName("y"), Conversion: -1,
				FormatSpec: &ast.JoinedStr{Values: []ast.ExprTy{uConst(uInt(5))}}}}}},
		{py: `ast.Constant((1, 0x10**4000))`, e: uConst(ast.ConstTuple{uInt(1), new(big.Int).Lsh(big.NewInt(1), 16000)})},
		{py: `ast.Constant(frozenset({0x10**4000}))`, e: uConst(ast.ConstFrozenSet{new(big.Int).Lsh(big.NewInt(1), 16000)})},
		{py: `ast.Constant(10**4300 - 1)`, e: uConst(uPow10(4300, -1))},
		{py: `ast.Constant(10**4300)`, e: uConst(uPow10(4300, 0))},
		{py: `ast.Constant(-(10**4300 - 1))`, e: uConst(new(big.Int).Neg(uPow10(4300, -1)))},
		{py: `ast.Constant(-(10**4300))`, e: uConst(new(big.Int).Neg(uPow10(4300, 0)))},
		{py: `ast.Constant(10**640)`, e: uConst(uPow10(640, 0))},
		{py: `ast.Constant(-(10**640))`, e: uConst(new(big.Int).Neg(uPow10(640, 0)))},
	}
	pys := make([]string, len(cases))
	for i, c := range cases {
		pys[i] = c.py
	}
	req, err := json.Marshal(map[string]any{"cases": pys})
	if err != nil {
		t.Fatal(err)
	}
	cmd := cpytest.Command(t, "-c", builtASTOracle)
	cmd.Stdin = bytes.NewReader(append(req, '\n'))
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("CPython: %v", err)
	}
	var replies []struct {
		Repr  *string  `json:"repr"`
		Error []string `json:"error"`
		Cause []string `json:"cause"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(out), &replies); err != nil {
		t.Fatalf("CPython's reply: %v: %q", err, out)
	}
	if len(replies) != len(cases) {
		t.Fatalf("CPython gave %d results for %d cases", len(replies), len(cases))
	}
	for i, c := range cases {
		r := replies[i]
		var want string
		switch {
		case r.Repr != nil:
			want = *r.Repr
		case c.departure:
			if r.Cause == nil {
				t.Errorf("%s: CPython raises %s: %s without a cause", c.py, r.Error[0], r.Error[1])
				continue
			}
			want = r.Cause[0] + ": " + r.Cause[1]
		default:
			want = r.Error[0] + ": " + r.Error[1]
		}
		var have string
		s, ex := _PyAST_ExprAsUnicode(c.e)
		if ex != nil {
			have = ex.Type + ": " + ex.Msg
		} else {
			have = ast.ReprStr(s)
		}
		if have != want {
			t.Errorf("%s\n  CPython: %s\n  orochi: %s", c.py, abbreviate(want), abbreviate(have))
		}
	}
}

// abbreviate shortens the long strings of the int limit cases.
func abbreviate(s string) string {
	if len(s) > 200 {
		return fmt.Sprintf("%s...%s (%d bytes)", s[:80], s[len(s)-40:], len(s))
	}
	return s
}

// TestPriorityLevels checks the values of the PR_* enum of ast_unparse.c.
func TestPriorityLevels(t *testing.T) {
	levels := []int{PR_TUPLE, PR_TEST, PR_OR, PR_AND, PR_NOT, PR_CMP, PR_EXPR, PR_BXOR, PR_BAND,
		PR_SHIFT, PR_ARITH, PR_TERM, PR_FACTOR, PR_POWER, PR_AWAIT, PR_ATOM}
	for i, l := range levels {
		if l != i {
			t.Errorf("priority levels %v", levels)
			break
		}
	}
	if PR_BOR != PR_EXPR {
		t.Errorf("PR_BOR is %d, PR_EXPR %d", PR_BOR, PR_EXPR)
	}
}

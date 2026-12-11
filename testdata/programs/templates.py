"""Template strings (codegen_template_str, codegen_interpolation) and
formatted strings (codegen_joined_str, codegen_formatted_value)."""


def show(t):
    parts = [(i.value, i.expression, i.conversion, i.format_spec) for i in t.interpolations]
    print(type(t).__name__, t.strings, parts)


# The strings and the interpolations between them: an empty string before
# an interpolation that starts the template or follows another one, and
# after one that ends it.
def f(x):
    return t'a{x}b'
show(f(1))
x, y, z, w, p = 3.14159, 'yy', 'zz', 10, 3
show(t'{x}')
show(t'')
show(t'abc')
show(t'{x}{y}')
show(t'{x}' t'{y}')
show(t'a' t'b{x}' t'c')

# Conversions, format specs with nested fields, and the debug form, which
# puts the expression's text in the strings and converts with repr unless
# a format spec or a conversion is given.
show(t'a{x!r}b{y!s:>10}c{z!a:{w}.{p}}')
show(t'{x=}')
show(t'{x = !s:^10}')
show(t'{x=:.2f}')
show(t'{x:{w:{p}}}')
show(t'{x:}')
show(t'{x!r:}')
show(t"""multi
{x
}
line {y!r}
""")

# In functions, comprehensions, class bodies, generators and coroutines.
for tt in [t'{i}-{j}' for i in range(3) for j in (t'{i}',)]:
    show(tt)
class C:
    a = t'{x}'
    b = [t'{q}' for q in range(2)]
    c = {t'{k}'.strings: k for k in 'ab'}
show(C.a)
for b in C.b:
    show(b)
print(C.c)

def gen():
    return t'{(yield 5)}', t'{(lambda: x)()}'
g = gen()
print(next(g))
try:
    g.send('sent')
except StopIteration as e:
    for tt in e.value:
        show(tt)

async def coro(v):
    return t'{v}!'
c = coro(7)
try:
    c.send(None)
except StopIteration as e:
    show(e.value)

def deep(n):
    return t'{n}' if n == 0 else t'{deep(n - 1)}'
show(deep(3).interpolations[0].value.interpolations[0].value)

# A name that the code does not assign before the template reads it.
namespace = {'x': 5}
exec(compile("r = t'{x}'", '<s>', 'exec'), namespace)
show(namespace['r'])
try:
    exec(compile("t'{undefined_name}'", '<s>', 'exec'), {})
except NameError as e:
    print('NameError', e)

# More strings than _PY_STACK_USE_GUIDELINE: no constant tuple, and an
# f-string of more values joins them with str.join.
long = eval("t'" + "".join("a{%d}" % i for i in range(20)) + "'")
show(long)
print(eval("f'" + "".join("a{%d}" % i for i in range(20)) + "'"))
print(eval("t'" + "".join("{%d}" % i for i in range(40)) + "'").strings)

# Formatted strings.
print(f'{x:>{w}}' + f'' + f'{x}' + f'a' + f'{x!r}{y}' + f'{x=}' + f'{y!a:>{w}.{p}}')

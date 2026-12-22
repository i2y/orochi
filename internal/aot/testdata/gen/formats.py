"""f-strings, %, str, repr, ascii and format of the built-in values, and the
numbers in strs."""


# f-strings.

def f_int(i: int) -> str:
    return f'{i}'


def f_float(x: float) -> str:
    return f'{x}'


def f_bool(b: bool) -> str:
    return f'{b}'


def f_text(s: str) -> bool:
    return f'{s}' is s


def f_none() -> str:
    n = None
    return f'<{n}>'


def f_ints(i: int, j: int) -> str:
    return f'{i} + {j} = {i + j}\n'


def f_mixed(s: str, i: int, x: float) -> str:
    return f'{s}[{i}] is {x}, {i > 1}'


def f_two(a: str, b: str) -> str:
    return f'{a}{b}'


def f_wide(s: str, i: int) -> str:
    return f'あ{i}{s}\U0001f600{i}'


def f_latin(i: int) -> str:
    return f'é{i}'


def f_choice(i: int, b: bool) -> str:
    """The digits of an int wait while the rest of the f-string runs."""
    return f'{i}{"yes" if b else "no"}{i and 7}.'


def f_call(i: int, j: int) -> str:
    return f'{i}:{f_int(j)}:{f_quotient(i, j)}'


def f_quotient(i: int, j: int) -> str:
    return f'{i}/{j}={i // j}'


def f_nested(i: int, j: int) -> str:
    return f'{f"{i}-{j}"}|{i:{"x"}}'


def width_int(i: int, w: int) -> str:
    return f'{i:{w}}|{i:0{w}}|{w}'


def width_float(x: float, w: int, p: int) -> str:
    return f'{x:{w}.{p}f}'


def f_local(i: int) -> str:
    s = f'{i}'
    return s + f'{i}{s}'


def f_loop(n: int) -> str:
    r = ''
    for i in range(n):
        r += f'{i},{i * i}; '
    return r


def f_repr(s: str, x: float) -> str:
    return f'{s!r} {x!r} {s!s} {s!a} {x!s:>8}'


def f_debug(i: int, s: str) -> str:
    return f'{i=} {s=}'


# Format specifications.

def f_spec_int(i: int) -> str:
    return f'{i:d}|{i:5}|{i:<5}|{i:05d}|{i:+}|{i:,}|{i:x}|{i:#x}|{i:b}|{i:o}|{i:^7}|{i:e}|{i:_}'


def f_spec_float(x: float) -> str:
    return f'{x:.2f}|{x:8.3f}|{x:g}|{x:e}|{x:.0f}|{x:,.1f}|{x:+.3e}|{x:.1%}|{x:<12}|{x:n}|{x:08.2f}'


def f_spec_bool(b: bool) -> str:
    return f'{b:d}|{b:5}|{b!s:>6}|{b:}'


def f_spec_text(s: str) -> str:
    return f'{s:5}|{s:>5}|{s:^5}|{s:.2}|{s:*<4.1}|{s:s}'


def f_spec_chars(i: int) -> str:
    return f'{i:c}'


def f_spec_wrong(s: str) -> str:
    return f'{s:d}'


def f_spec_none(i: int) -> str:
    n = None
    if i > 1:
        return f'{n:5}'
    return f'{n:}'


def spec_int(i: int, spec: str) -> str:
    return f'{i:{spec}}'


def spec_float(x: float, spec: str) -> str:
    return f'{x:{spec}}'


def spec_bool(b: bool, spec: str) -> str:
    return f'{b:{spec}}'


# str, repr and ascii.

def str_int(i: int) -> str:
    return str(i)


def str_float(x: float) -> str:
    return str(x)


def str_bool(b: bool) -> str:
    return str(b)


def str_text(s: str) -> bool:
    return str(s) is s


def str_none() -> str:
    return str(None)


def repr_int(i: int) -> str:
    return repr(i) + ascii(i)


def repr_float(x: float) -> str:
    return repr(x) + ascii(x)


def repr_bool(b: bool) -> str:
    return repr(b) + ascii(b)


def repr_text(s: str) -> str:
    return repr(s)


def ascii_text(s: str) -> str:
    return ascii(s)


def repr_none() -> str:
    return repr(None) + ascii(None)


def digits(n: int) -> int:
    total = 0
    for c in str(n):
        if '0' <= c <= '9':
            total += ord(c) - 48
    return total


# %.

def percent_int(i: int) -> str:
    return '%d items' % i


def percent_forms(i: int) -> str:
    return '%5d|' % i + '%-5d|' % i + '%05d' % i + '%x' % i + '%s' % i + '%r' % i + '%%%i' % i


def percent_float(x: float) -> str:
    return '%.2f' % x + '%g' % x + '%8.3e' % x + '%s' % x


def percent_int_of_float(x: float) -> str:
    return '%d' % x


def percent_text(s: str) -> str:
    return '<%s>' % s + '%5s' % s + '%.1s' % s + '%r' % s


def percent_bool(b: bool) -> str:
    return '%s' % b + '%d' % b


def percent_wrong(s: str) -> str:
    return '%d' % s


def percent_none(i: int) -> str:
    return '%s' % None


def percent_two(i: int, j: int) -> str:
    return '%d:%02d' % (i, j)


def percent_three(i: int, s: str, x: float) -> str:
    return '%5d %-6s %.3f%%' % (i, s, x)


def percent_missing(i: int, j: int) -> str:
    return '%d' % (i, j)


def percent_loop(n: int) -> str:
    r = ''
    for i in range(n):
        r += '%d;' % i
    return r


def format_int(form: str, i: int) -> str:
    return form % i


def format_text(form: str, s: str) -> str:
    return form % s


def format_in_place(form: str, x: float) -> str:
    form %= x
    return form


# Numbers in strs.

def num_int(s: str) -> int:
    return int(s)


def num_float(s: str) -> float:
    return float(s)


def num_base(s: str, base: int) -> int:
    return int(s, base)


def num_hex(s: str) -> int:
    return int(s, 16)


def num_sum(s: str, n: int) -> int:
    total = 0
    for i in range(n):
        total += int(s) + i
    return total


def num_round_trip(i: int) -> bool:
    return int(str(i)) == i


def num_round_trip_float(x: float) -> bool:
    return float(repr(x)) == x


def format_builtin(form: str, i: int) -> str:
    return format(i) + format(i, '>5') + format('a', '^3') + format(None) + format(i > 0) + form % i


def spec_format(spec: str, x: float) -> str:
    return format(x, spec)


def method_format(i: int, s: str) -> str:
    return '{}: {!r}'.format(i, s) + '{1:>4}{0:03}{{}}'.format(i, s) + '|'.format()


def method_format_missing(i: int) -> str:
    return '{} {}'.format(i)


def method_format_attribute(i: int) -> str:
    return '{0.real}'.format(i)


def width_method_format(s: str, n: int) -> str:
    return '{:>{}}'.format(s, n)

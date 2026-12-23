# Writes what the regex crate says about patterns: lines of JSON
# [pattern, error or null, [texts], "1 or 0 for each text"].
# The crate is the one in pydantic-core, reached through a str schema.
#
#   python3.14 oracle.py <regex-syntax>/src <random patterns> <seed>
#
# with pydantic-core 2.50.5 on sys.path. The patterns are those in the tests
# of regex-syntax (if the first argument is not -), then random ones.
import json
import random
import re
import sys
from pathlib import Path

from pydantic_core import SchemaError, SchemaValidator

PREFIX = 'Error building "str" validator:\n  SchemaError: '

TEXTS = [
    '', 'a', 'b', 'A', 'z', '0', '_', ' ', '\n', '\r', '\r\n', 'ab', 'ba', 'abc', 'aaa', 'a b', 'foo bar', 'a\nb',
    'a\r\nb', '\na', 'a\n', 'é', 'δ', 'Δ', 'ſ', 'K', '٣', '日本語', '😀', 'e\u0301', '-', '--', 'a-b', '&', '~', ']', '[',
    '^', '$', '\\', '{', '}', '(', '\x00', '\x7f', '\x80', '\ud7ff', '\ue000', '\U0010ffff', '\u2028', '\x85', '\u200d',
]


def from_tests(src):
    for name in 'ast/parse.rs', 'hir/translate.rs', 'hir/print.rs', 'hir/literal.rs', 'ast/print.rs':
        text = Path(src, name).read_text()
        text = text[text.index('mod tests {'):]
        for m in re.finditer(r'\br(#*)"(.*?)"\1|(?<![r#\\\'])"((?:[^"\\\n]|\\.)*)"', text, re.S):
            if m[2] is not None:
                yield m[2]
            else:
                s = re.sub(r'\\u\{([0-9a-fA-F]+)\}', lambda u: chr(int(u[1], 16)), m[3])
                s = re.sub(r'\\x([0-9a-fA-F]{2})', lambda u: chr(int(u[1], 16)), s)
                for a, b in ('\\n', '\n'), ('\\r', '\r'), ('\\t', '\t'), ('\\0', '\0'), ('\\"', '"'), ('\\\\', '\\'):
                    s = s.replace(a, b)
                yield s


LITERALS = list('abcxyzABCkKsS019_ -,.&~#') + ['é', 'δ', 'Δ', 'ß', 'ſ', 'K', '日', '😀', '\n', '\r', '\t']
ESCAPES = [r'\.', r'\\', r'\n', r'\r', r'\t', r'\a', r'\f', r'\v', r'\x41', r'\x7F', r'\u00e9', r'\u{3b4}', r'\U0001F600',
           r'\x{1F600}', r'\-', r'\#', r'\ ', r'\&', r'\~', r'\]', r'\[', r'\^', r'\$', r'\{', r'\}', r'\/', r'\%']
CLASSES = [r'\d', r'\D', r'\s', r'\S', r'\w', r'\W', r'\pL', r'\PL', r'\p{Greek}', r'\p{L}', r'\P{Lu}', r'\p{Ll}',
           r'\p{sc=Greek}', r'\p{scx=Hira}', r'\p{gc:Nd}', r'\p{gc!=Nd}', r'\p{Alphabetic}', r'\p{age=6.0}',
           r'\p{any}', r'\P{any}', r'\p{ascii}', r'\p{Assigned}', r'\p{sc}', r'\p{cf}', r'\p{gcb=Extend}',
           r'\p{wb=ALetter}', r'\p{sb=Lower}', r'\p{White_Space}', r'\p{Is_Greek}', r'\p{Emoji}', r'\pN', r'\p{isc}',
           r'\p{Foo}', r'\p{sc=Foo}', r'\p{Foo=Bar}', r'\p{ccc=1}', r'\p{Han}', r'\p{ N d }']
ASSERTIONS = ['^', '$', r'\A', r'\z', r'\b', r'\B', r'\<', r'\>', r'\b{start}', r'\b{end}', r'\b{start-half}',
              r'\b{end-half}']
ASCII = ['alnum', 'alpha', 'ascii', 'blank', 'cntrl', 'digit', 'graph', 'lower', 'print', 'punct', 'space', 'upper',
         'word', 'xdigit', 'foo', '^alpha', '^space', '^ascii']
FLAGS = ['i', 'm', 's', 'U', 'u', 'R', 'x', '-u', '-i', 'i-u', 'mR', 'im', 'x', 'is', 'mi-s', 'm']
REPEAT = ['*', '+', '?', '*?', '+?', '??', '{2}', '{1,2}', '{1,}', '{0,1}', '{0}', '{,3}', '{ 2 , 3 }', '{2}?', '{3,2}',
          '{0,0}', '{1}', '{1,1}?']


def item(r, depth):
    n = r.random()
    if n < .4:
        return r.choice(LITERALS)
    if n < .55:
        a, b = sorted(r.sample('abcxyzABCKSkséδΔſ日😀09', 2))
        return a + '-' + b
    if n < .65:
        return r.choice(ESCAPES)
    if n < .78:
        return r.choice(CLASSES)
    if n < .86:
        return '[:' + r.choice(ASCII) + ':]'
    if depth > 2:
        return 'q'
    return bracket(r, depth + 1)


def bracket(r, depth=0):
    s = '[' + r.choice(['', '', '^'])
    s += ''.join(item(r, depth) for _ in range(r.randint(1, 4)))
    while r.random() < .25:
        s += r.choice(['&&', '--', '~~']) + ''.join(item(r, depth) for _ in range(r.randint(0, 2)))
    return s + ']'


def expr(r, depth=0):
    n = r.random()
    if depth > 4 or n < .35:
        s = r.choice(LITERALS) if r.random() < .8 else r.choice(ESCAPES)
    elif n < .42:
        s = '.'
    elif n < .5:
        s = r.choice(CLASSES)
    elif n < .6:
        s = bracket(r)
    elif n < .7:
        s = r.choice(ASSERTIONS)
    elif n < .75:
        s = '(?' + r.choice(FLAGS) + ')'
    elif n < .85:
        s = r.choice(['(', '(', '(?:', '(?<n%d>' % r.randint(0, 99), '(?P<n%d>' % r.randint(0, 99),
                      '(?' + r.choice(FLAGS) + ':']) + expr(r, depth + 1) + ')'
    elif n < .93:
        s = '|'.join(expr(r, depth + 1) if r.random() < .9 else '' for _ in range(r.randint(2, 4)))
    else:
        s = ''.join(expr(r, depth + 1) for _ in range(r.randint(2, 4)))
    if r.random() < .25:
        s += r.choice(REPEAT)
    return s


def mutate(r, s):
    for _ in range(r.randint(1, 3)):
        i = r.randint(0, len(s))
        n = r.random()
        if n < .4:
            s = s[:i] + s[i + 1:]
        elif n < .8:
            s = s[:i] + r.choice('()[]{}\\?*+|^$-&~:<>=!,#PpxuUbB\n 12' + 'aéz') + s[i:]
        else:
            s = s[:i]
    return s


def random_pattern(r):
    s = ''.join(expr(r) for _ in range(r.randint(1, 4)))
    if r.random() < .15:
        s = '(?' + r.choice(FLAGS) + ')' + s
    if r.random() < .25:
        s = mutate(r, s)
    return s


def random_texts(r, pattern):
    alphabet = [c for c in pattern if c not in '\\()[]{}?*+|^$'] + list('ab \nδ1')
    texts = set(r.sample(TEXTS, 8))
    for _ in range(6):
        texts.add(''.join(r.choice(alphabet) for _ in range(r.randint(1, 8))))
    return sorted(texts)


def ask(pattern, texts):
    try:
        v = SchemaValidator({'type': 'str', 'pattern': pattern})
    except SchemaError as e:
        s = str(e)
        assert s.startswith(PREFIX), s
        return s[len(PREFIX):], ''
    return None, ''.join('01'[v.isinstance_python(t)] for t in texts)


def main():
    src, count, seed = sys.argv[1], int(sys.argv[2]), int(sys.argv[3])
    r = random.Random(seed)
    seen = set()

    def patterns():
        if src != '-':
            yield from from_tests(src)
        for _ in range(count):
            yield random_pattern(r)

    for pattern in patterns():
        if pattern in seen or len(pattern) > 2000:
            continue
        seen.add(pattern)
        try:
            pattern.encode()
        except UnicodeEncodeError:
            continue
        texts = random_texts(r, pattern)
        try:
            error, results = ask(pattern, texts)
        except BaseException as e:
            if type(e).__name__ != 'PanicException':
                raise
            error, results = 'PANIC ' + str(e), ''
        print(json.dumps([pattern, error, [] if error else texts, results], ensure_ascii=True, separators=(',', ':')))


main()

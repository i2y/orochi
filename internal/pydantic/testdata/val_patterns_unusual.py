# Patterns of the Rust engine that are seldom written: the errors of patterns
# of several lines, byte classes, comments and spaces, names of groups, and
# patterns put together at random.
import random

from pydantic_core import SchemaError, SchemaValidator, ValidationError

SUBJECTS = ['', 'a', 'A', 'é', 'É', 'ß', 'ſ', '\u212a', 'K', 'k', 'σ', 'ς', 'Σ', '\n', 'a\nb', '\r\n', '0', '٣', '_', ' ', '\u2028', '\xff', '\U0001f600', 'ab ab', 'x' * 30, '-', ']', '#', 'kKé b', 'aab\nabk']


def matches(validator, subject):
    try:
        validator.validate_python(subject)
    except ValidationError:
        return '.'
    return 'M'


def show(pattern):
    try:
        validator = SchemaValidator({'type': 'str', 'pattern': pattern}, {'regex_engine': 'rust-regex'})
    except SchemaError as e:
        print(ascii(pattern), ascii(str(e)))
    else:
        print(ascii(pattern), ''.join(matches(validator, s) for s in SUBJECTS))


SEVERAL_LINES = ['(?x)\n a\n (b\n', '(?x)\n a\n [b\n', '(?x)a\n\\p{Foo}\n b', 'a\n(?P<n>b)\n(?P<n>c)', '(?P<n>a)(?P<n>b)', '\n\n\n(', 'a\n**', 'a{2\n}', '[a\n-\\d]', '[z-\na]', '\\\n', '(?i\n)', 'é\n(é', 'é(?P<é>a)(?P<é>b)', '\t(\t', '\U0001f600(', '[\n[:foo:]\n]']
FLAGS = ['(?ii)', '(?i-i)', '(?--i)', '(?-)', '(?i-)', '(?', '(?y)a', '(?i', '(?i:a', '(?i)', 'a(?i)b|c', '(?U)a+', '(?U)a+?', '(?mR)^a$', '(?R).', '(?sU).+', '(?=a)', '(?!a)', '(?<=a)', '(?<!a)']
NAMES = ['(?P', '(?P<', '(?P<a', '(?P<>a)', '(?P<1a>b)', '(?P<a.b>c)', '(?P<a[0]>c)', '(?P<_>c)', '(?<a>b)', '(?<é1>b)', '(?<ª>b)', '(?<\u0301>b)', '(?<a\u0301>b)', '(?<٣>b)', '(?<\U0001f600>b)', '(?<漢字>b)', '(?<a-b>c)']
ESCAPES = ['\\1', '\\0', '\\8', '\\x', '\\x4', '\\xg', '\\x{', '\\x{}', '\\x{110000}', '\\x{d800}', '\\x{41}', '\\u0041', '\\U00000041', '\\U00110000', '\\u004', '\\Z', '\\G', '\\R', '\\X', '\\h', '\\c', '\\e', '\\a\\f\\v\\t', '\\é', '\\ ', '\\_', '\\<a', '\\>', '\\b{start}', '\\b{end-half}', '\\b{foo}', '\\b{', '\\b{sta', '\\b{2}']
PROPERTIES = ['\\p', '\\p{', '\\p{}', '\\pL', '\\p{L', '\\p{sc=Greek}', '\\p{sc!=Greek}', '\\p{scx=Greek}', '\\p{^L}', '\\P{^L}', '\\p{isc}', '\\p{Is Greek}', '\\p{age=6.0}', '\\p{age=99}', '\\p{gcb=Extend}', '\\p{wb=Katakana}', '\\p{sb=Lower}', '\\p{Any}', '\\p{ASCII}', '\\p{Assigned}', '\\p{foo=bar}', '\\p{LC}', '\\p{cf}', '\\p{sc}', '\\p{lc}', '\\p{=}', '\\p{=a}', '\\p{a=}', '\\p{!=a}']
BYTES = ['(?-u)a', '(?-u)\\xff', '(?-u)[\\xff]', '(?-u)\\w', '(?-u)\\W', '(?-u).', '(?-u)[^a]', '(?-u)é', '(?-u)[é]', '(?-u)\\pL', '(?i-u)k', '(?i-u)[a-k]', '(?i-u)[K-S]', '(?i-u)[^a-k]', '(?i-u:[a-k])é', '(?i)[ſ-ß]', '(?-u)\\b', '(?-u)\\B', '(?-u:\\d+)', '(?-u:\\x{100})', '(?-u:[[:^alpha:]])', '(?-u:[a&&b])']
SPACES = ['(?x)[ a - # c\n z ]', '(?x)[a # c\n]', '(?x)[ ^ a ]', '(?x)[ [ a ] && [ a b ] ]', '(?x)a # c\n b', '(?x) a { 2 }', '(?x)a {2 , 3}', '(?x)( ?P<a>b)', '(?x)(?P<a> b )', '(?x)\\ a', '(?x)[\\ ]', '(?x)[#]', '(?x)\\x{ 4 1 }', '(?x)\\p { L }', '(?x)(?-x: a) b', '(?x)[a\n#]\n]', '(?x)[a#']
CLASSES = ['[', '[]', '[]a]', '[^]', '[a-', '[a-]', '[-a]', '[--a]', '[a--b]', '[a---]', '[a&&]', '[&&a]', '[a~~b]', '[a-z&&[^aeiou]--[xyz]~~[b]]', '[[a]', '[[:alpha:]', '[[:foo:]]', '[[:]', '[a-\\d]', '[z-a]', '[\\b]', '[\\A]', '[^\\s\\S]', '[^\\x{0}-\\x{10ffff}]', '[^a&&^b]', '[\\p{L}--\\p{Lu}]']
REPEATS = ['a**', 'a+?', 'a???', 'a{2}{3}', 'a{,3}', 'a{3,2}', 'a{', 'a{}', 'a{a}', 'a{1,', 'a{99999999999}', 'a{1001}', '{2}', '*', '|*', '(*)', '^*', '$+', '\\b*', '()', '(|)', '|', ')', 'a)', '((a)', '\\', '[\\', '(\\']
for title in 'SEVERAL_LINES', 'FLAGS', 'NAMES', 'ESCAPES', 'PROPERTIES', 'BYTES', 'SPACES', 'CLASSES', 'REPEATS':
    print(title)
    for pattern in globals()[title]:
        show(pattern)

print('columns and line numbers')
for before in 'a\n', '\n' * 9, '\n' * 12, 'é' * 90 + '\n', 'x' * 200:
    for pattern in '(', '(?P<n>a)\n\n(?P<n>b)', '[z-a]', 'a{3,2}\n', '(\n\n)\n(':
        show(before + pattern)

print('at random')
PIECES = ['a', 'b', 'k', 'K', 'é', 'ß', '.', '\\w', '\\W', '\\d', '\\s', '\\b', '\\B', '^', '$', '(', ')', '(?:', '(?i:', '(?-u:', '(?i-u:', '(?x:', '(?m:', '(?P<n>', '(?<m>', '[', ']', '[^', '[a-k]', '[[:alpha:]]', '&&', '--', '~~', '-', '|', '*', '+', '?', '{2}', '{1,3}', '{,2}', '\n', ' ', '#', '\\pL', '\\p{Greek}', '\\x{e9}', '\\xff', '\\b{start}', ',', '<', '>']
WHOLE = ['a', 'b', 'k', '[a-k]', '[^a]', '\\w', '\\b', '(?i-u:[a-k])', '(?-u:\\w)', '.', '(a|ab)', '(?:b|)', '\\pL', '(?i:ß|k)', '^', '$', 'é', '(?m:^)', '(?m:$)', '\\s']
REPEAT = ['', '', '', '*', '+', '?', '*?', '+?', '??', '{2}', '{1,2}', '{0,2}?', '{2,}']
source = random.Random(5)
for _ in range(500):
    show(''.join(source.choice(PIECES) for _ in range(source.randint(1, 8))))
for _ in range(500):
    show(source.choice(['', '^', '(?i)', '(?s)', '(?x)']) + ''.join(source.choice(WHOLE) + source.choice(REPEAT) for _ in range(source.randint(1, 6))) + source.choice(['', '$']))

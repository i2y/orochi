"""Digests of what the original makes of hosts with every code point, in contexts that show its properties.

    PYTHONPATH=<folder with pydantic_core 2.50.5> python3.14 idna_sweep.py > idna_sweep.out

A line of the output has the context, the first code point of a block of 4096 and the start of the SHA-256 digest of the block's results.
With a context and a block as arguments the program prints the results themselves.
"""
import hashlib
import sys

from pydantic_core import Url, ValidationError

BLOCK = 4096
# The assigned characters are below 0x32400 and in the first block of plane 14.
STARTS = [*range(0, 0x33000, BLOCK), 0xE0000, 0xF0000, 0x10F000]

HEBREW, ARABIC, MONGOLIAN, ARABIC_DIGIT = '\u05D0', '\u0628', '\u1820', '\u0661'
ZWNJ, ZWJ = '\u200C', '\u200D'
CONTEXTS = {
    'middle': lambda c: f'a{c}b',
    'first': lambda c: f'x.{c}b',
    'virama': lambda c: f'a{c}{ZWJ}b',
    'joins-left': lambda c: f'{c}{ZWNJ}{MONGOLIAN}',
    'joins-right': lambda c: f'{MONGOLIAN}{ZWNJ}{c}',
    'transparent': lambda c: f'{MONGOLIAN}{c}{ZWNJ}{c}{MONGOLIAN}',
    'joins-left-rtl': lambda c: f'{c}{ZWNJ}{ARABIC}',
    'joins-right-rtl': lambda c: f'{ARABIC}{ZWNJ}{c}',
    'transparent-rtl': lambda c: f'{ARABIC}{c}{ZWNJ}{c}{ARABIC}',
    'is-bidi': lambda c: f'{c}.1a',
    'bidi-first': lambda c: f'{c}a.{HEBREW}',
    'bidi-ltr': lambda c: f'a{c}b.{HEBREW}',
    'bidi-ltr-last': lambda c: f'a{c}.{HEBREW}',
    'bidi-rtl': lambda c: f'{HEBREW}{c}{HEBREW}',
    'bidi-rtl-last': lambda c: f'{HEBREW}{c}',
    'bidi-european': lambda c: f'{HEBREW}1{c}{HEBREW}',
    'bidi-arabic': lambda c: f'{HEBREW}{ARABIC_DIGIT}{c}{HEBREW}',
    'marks': lambda c: f'a{c}\u0301\u0323\u0345',
    'marks-before': lambda c: f'e\u0301\u0323{c}',
    'composes': lambda c: f'{c}\u0338',
    'punycode': lambda c: 'xn--' + f'a{c}b'.encode('punycode').decode(),
    'opaque': None,
}


def result(context, c):
    make = CONTEXTS[context]
    try:
        return Url(f'http://{make(c)}/' if make else f'x://a{c}b/{c}?{c}#{c}').__str__()
    except ValidationError as e:
        return '!' + e.errors()[0]['ctx']['error']


def results(context, start):
    for c in range(start, start + BLOCK):
        if not 0xD800 <= c < 0xE000:
            yield f'{c:X} {result(context, chr(c))}\n'


if len(sys.argv) == 3:
    sys.stdout.reconfigure(encoding='utf-8')
    sys.stdout.writelines(results(sys.argv[1], int(sys.argv[2], 16)))
else:
    for context in CONTEXTS:
        for start in STARTS:
            digest = hashlib.sha256(''.join(results(context, start)).encode()).hexdigest()
            print(f'{context} {start:X} {digest[:16]}')

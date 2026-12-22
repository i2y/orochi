"""Writes names.txt: which characters a pattern can have in four places, asked of the original pydantic_core.

    python3.14 names.py > names.txt

A line holds the place (its index in PLACES), a character in hexadecimal, and whether the characters from this one up to the next line's
are allowed. In the place 2, allowed means that the character is ignored as white space.
"""

from pydantic_core import SchemaError, SchemaValidator

PLACES = ['(?P<%s>x)', '(?P<a%s>x)', '(?x)^%sx', '\\%s']


def allowed(place, c):
    if place == 2 and c in '()[]{}*+?\\|':
        return False
    try:
        v = SchemaValidator({'type': 'str', 'pattern': PLACES[place] % c})
    except SchemaError:
        return False
    return place != 2 or v.isinstance_python('x')


for place in range(len(PLACES)):
    last = None
    for c in [*range(0xD800), *range(0xE000, 0x33500), *range(0xE0000, 0xE0200)]:
        now = allowed(place, chr(c))
        if now != last:
            print(place, f'{c:x}', int(now))
            last = now

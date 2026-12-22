"""Operations on bytes and bytearrays."""


def b_len(b: bytes) -> int:
    return len(b)


def b_item(b: bytes, i: int) -> int:
    return b[i]


def b_slice(b: bytes, i: int, j: int) -> bytes:
    return b[i:j]


def b_head(b: bytes, i: int) -> bytes:
    return b[:i] + b[i:]


def b_step(b: bytes, k: int) -> bytes:
    return b[::k]


def b_reversed(b: bytes) -> bytes:
    return b[::-1]


def b_last(b: bytes) -> bytes:
    return b[-1:] + b[1:3]


def b_concat(b: bytes, c: bytes) -> bytes:
    return b + c


def b_repeat(b: bytes, n: int) -> bytes:
    return b * n + n * b


def b_equal(b: bytes, c: bytes) -> bool:
    return b == c


def b_order(b: bytes, c: bytes) -> int:
    return (b < c) + 2 * (b <= c) + 4 * (b > c) + 8 * (b >= c) + 16 * (b != c)


def b_same(b: bytes, c: bytes) -> bool:
    return b is c or b[:] is b


def b_has(b: bytes, c: bytes) -> bool:
    return c in b


def b_has_int(b: bytes, i: int) -> bool:
    return i in b and i not in b'xyz'


def b_truth(b: bytes) -> int:
    if b:
        return 1
    return 2 if not b else 3


def b_bool(b: bytes) -> bool:
    return bool(b)


def b_sum(b: bytes) -> int:
    total = 0
    for x in b:
        total += x
    return total


def b_checksum(b: bytes) -> int:
    """Adler-32."""
    x = 1
    y = 0
    for c in b:
        x = (x + c) % 65521
        y = (y + x) % 65521
    return y << 16 | x


def b_index_loop(b: bytes) -> int:
    n = 0
    i = 0
    while i < len(b):
        if b[i] == 97:
            n += 1
        i += 1
    return n


def b_constant(i: int) -> int:
    return b'0123456789abcdef'[i]


def b_constants(b: bytes) -> bytes:
    if b == b'ab':
        return b''
    return b'<' + b + b'>'


def b_copy(b: bytes) -> bool:
    return bytes(b) is b


def width_bytes(n: int) -> bytes:
    return bytes(n)


def b_from_array(b: bytearray) -> bytes:
    return bytes(b)


def a_len(a: bytearray) -> int:
    return len(a)


def a_item(a: bytearray, i: int) -> int:
    return a[i]


def a_store(a: bytearray, i: int, x: int) -> bytearray:
    a[i] = x
    return a


def a_slice(a: bytearray, i: int, j: int) -> bytearray:
    return a[i:j]


def a_step(a: bytearray, k: int) -> bytearray:
    return a[::k]


def a_concat(a: bytearray, b: bytes) -> bytearray:
    return a + b


def a_of_bytes(a: bytearray, b: bytes) -> bytes:
    return b + a


def a_extend_in_place(a: bytearray, b: bytes) -> bool:
    before = a
    a += b
    a += before[:2]
    return a is before


def a_repeat(a: bytearray, n: int) -> bytearray:
    return a * n


def a_equal(a: bytearray, b: bytes) -> bool:
    return a == b and b == a


def a_has(a: bytearray, i: int) -> bool:
    return i in a


def a_truth(a: bytearray) -> bool:
    return not a


def a_sum(a: bytearray) -> int:
    total = 0
    for x in a:
        total = total * 3 + x
    return total


def a_grow(a: bytearray) -> int:
    """The loop sees the bytes that it adds."""
    n = 0
    for x in a:
        n += x
        if len(a) < 40:
            a += b'\x01'
    return n


def width_bytearray(n: int) -> bytearray:
    return bytearray(n)


def a_copy(b: bytes) -> bytearray:
    a = bytearray(b)
    if a:
        a[0] = 0
    return a


def a_reverse(b: bytes) -> bytes:
    a = bytearray(b)
    i = 0
    j = len(a) - 1
    while i < j:
        a[i], a[j] = a[j], a[i]
        i += 1
        j -= 1
    return bytes(a)


def a_sieve(n: int) -> int:
    marks = bytearray(n + 1)
    count = 0
    for i in range(2, n + 1):
        if marks[i]:
            continue
        count += 1
        for j in range(i * i, n + 1, i):
            marks[j] = 1
    return count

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


def b_new() -> bytes:
    return bytes()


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


# The methods.

def b_find(b: bytes, c: bytes) -> int:
    return b.find(c) * 1000 + b.rfind(c)


def b_find_at(b: bytes, c: bytearray, i: int) -> int:
    return b.find(c, i) * 10000 + b.rfind(c, 0, i) * 100 + b.find(c, i, -1)


def b_index(b: bytes, c: bytes) -> int:
    return b.index(c)


def b_rindex(b: bytes, c: bytes) -> int:
    return b.rindex(c, 1)


def b_count(b: bytes, c: bytes) -> int:
    return b.count(c) + 100 * b.count(c, 1)


def b_starts(b: bytes, c: bytes, i: int) -> int:
    return b.startswith(c) + 2 * b.endswith(c) + 4 * b.startswith(c, i) + 8 * b.endswith(c, None, i)


def b_decode(b: bytes) -> str:
    return b.decode()


def b_decode_ascii(b: bytes) -> str:
    return b.decode('ascii')


def b_decode_latin(b: bytes) -> str:
    return b.decode('latin-1') + b.decode(encoding='UTF_8', errors='ignore')


def b_join(b: bytes, c: bytes) -> bytes:
    return b.join([c, b, c]) + b.join((c, b))


def b_join_ints(b: bytes, xs: list[int]) -> bytes:
    return b.join(xs)


def b_hex(b: bytes) -> str:
    digits = b'0123456789abcdef'
    out = bytearray()
    for x in b:
        out.append(digits[x >> 4])
        out.append(digits[x & 15])
    return out.decode('ascii')


def a_find(a: bytearray, b: bytes) -> int:
    return a.find(b) * 1000 + a.rfind(b) + a.count(b) * 1000000


def a_index(a: bytearray, b: bytes) -> int:
    return a.index(b, 0, 9)


def a_rindex(a: bytearray, b: bytes) -> int:
    return a.rindex(b)


def a_starts(a: bytearray, b: bytes) -> bool:
    return a.startswith(b) or a.endswith(b)


def a_decode(a: bytearray) -> str:
    return a.decode()


def a_append(a: bytearray, i: int) -> bytearray:
    a.append(65)
    a.append(i)
    return a


def a_append_bool(a: bytearray, b: bool) -> int:
    a.append(b)
    return len(a)


def a_extend(a: bytearray, b: bytes) -> bytearray:
    a.extend(b)
    a.extend(a[:2])
    return a


def a_extend_itself(a: bytearray) -> bytearray:
    a.extend(a)
    return a


def a_pop(a: bytearray) -> int:
    return a.pop()


def a_pop_at(a: bytearray, i: int) -> int:
    return a.pop(i) * 1000 + a.pop(-1)


def a_clear(a: bytearray) -> bytearray:
    a.clear()
    return a


def b_split(b: bytes, c: bytes) -> list[bytes]:
    return b.split() + b.split(c) + b.rsplit(None, 1) + b.split(c, maxsplit=1) + b.rsplit(sep=c)


def b_split_some(b: bytes, c: bytes, i: int) -> list[bytes]:
    return b.split(c, i) + b.rsplit(c, i)


def b_lines(b: bytes) -> int:
    n = 0
    for line in b.splitlines():
        n = n * 3 + len(line)
    for line in b.splitlines(keepends=True):
        n = n * 3 + len(line)
    return n


def b_strip(b: bytes, c: bytes) -> bytes:
    return b.strip() + b'|' + b.lstrip(None) + b'|' + b.rstrip(c) + b.strip(c) + b.lstrip(c)


def b_strip_same(b: bytes) -> bool:
    return b.strip() is b


def b_cut(b: bytes, c: bytes) -> bytes:
    return b.removeprefix(c) + b'|' + b.removesuffix(c)


def b_partition(b: bytes, c: bytes) -> bytes:
    head, sep, tail = b.partition(c)
    x, y, z = b.rpartition(c)
    return tail + b'1' + sep + b'2' + head + b'3' + x + b'4' + y + b'5' + z


def b_replace(b: bytes, c: bytes) -> bytes:
    return b.replace(c, b'Z') + b.replace(b'a', c, 1) + b.replace(b'b', b'', count=2)


def b_case(b: bytes) -> str:
    return (b.upper() + b.lower()).hex()


def b_fields(b: bytes) -> dict[bytes, bytes]:
    out: dict[bytes, bytes] = {}
    for part in b.split(b';'):
        key, sep, value = part.partition(b'=')
        if sep:
            out[key.strip().lower()] = value.strip()
    return out

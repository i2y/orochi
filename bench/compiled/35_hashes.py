import time

MASK = 0xFFFFFFFFFFFFFFFF


def fnv1a(data: bytes) -> int:
    h = 0xCBF29CE484222325
    for byte in data:
        h = ((h ^ byte) * 0x100000001B3) & MASK
    return h


def crc_table() -> list[int]:
    table = []
    for n in range(256):
        for _ in range(8):
            n = n >> 1 ^ 0xEDB88320 if n & 1 else n >> 1
        table.append(n)
    return table


def crc32(data: bytes, table: list[int]) -> int:
    crc = 0xFFFFFFFF
    for byte in data:
        crc = table[(crc ^ byte) & 255] ^ crc >> 8
    return crc ^ 0xFFFFFFFF


def adler32(data: bytes) -> int:
    a, b = 1, 0
    for byte in data:
        a = (a + byte) % 65521
        b = (b + a) % 65521
    return b << 16 | a


class XorShift:
    def __init__(self, seed: int) -> None:
        self.state = seed

    def next(self) -> int:
        x = self.state
        x ^= x >> 12
        x ^= (x << 25) & MASK
        x ^= x >> 27
        self.state = x
        return (x * 0x2545F4914F6CDD1D) & MASK


def work() -> tuple[int, int, int, int]:
    data = bytes((i * i + 7 * i) % 251 for i in range(150_000))
    random = XorShift(88172645463325252)
    mixed = 0
    for _ in range(130_000):
        mixed ^= random.next() >> 11
    return fnv1a(data), crc32(data, crc_table()), adler32(data), mixed


start = time.perf_counter()
result = work()
elapsed = time.perf_counter() - start
if result != (6_249_845_192_382_042_557, 2_345_586_439, 3_180_781_928, 6_454_765_523_506_020):
    print("wrong", result)
print(f"{elapsed * 1000:.3f}")

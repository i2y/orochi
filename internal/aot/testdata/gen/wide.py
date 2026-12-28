# Ints past the int64s: between operations that bring them back, modulo a power
# of 2, and in loops in which they grow.

M64 = 0xFFFFFFFFFFFFFFFF
P = (1 << 61) - 1

# A product, a sum or a shift before a remainder or a mask.

def mul_mod(a: int, b: int, m: int):
    return a * b % m

def mul_add_mod(a: int, b: int, c: int, m: int):
    return (a * b + c) % m

def sub_from_mod(a: int, b: int, c: int, m: int):
    return (c - a * b) % m

def add_mod(a: int, b: int, m: int):
    return (a + b) % m

def lshift_mod(a: int, n: int, m: int):
    return (a << n) % m

def mul_shift(a: int, b: int, n: int, m: int):
    return (a * b >> n) & m

def mul_bits(a: int, b: int, c: int, m: int):
    return ((a * b | c) ^ b) % m

def mul_const(a: int):
    return a * 48271 % P

def step_by_step(a: int, b: int, m: int):
    x = a * b
    x += a
    x %= m
    return x

def kept(a: int, b: int, m: int):
    x = a * b
    y = x % m
    return x, y

def pow_mod(b: int, e: int, m: int):
    r = 1
    while e > 0:
        if e & 1:
            r = r * b % m
        b = b * b % m
        e >>= 1
    return r

# Word blocks.

def mask32(a: int, b: int):
    return (a * b + (a ^ b)) & 0xFFFFFFFF

def mask63(a: int, b: int):
    return (a * 6364136223846793005 + b) & 0x7FFFFFFFFFFFFFFF

def mask64(a: int, b: int):
    return (a * 6364136223846793005 - b) & 0xFFFFFFFFFFFFFFFF

def any_mask32(a, b):
    return (a * b + (a ^ b)) & 0xFFFFFFFF

def any_mask64(a, b):
    return ((a ^ (b & 255)) * 0x100000001b3) & 0xFFFFFFFFFFFFFFFF

def any_mixed(a, b: int):
    a = (a + b) & M64
    c = a >> 7
    d = c ^ a
    return a, d, (d << 13) & 0xFFFFFFFF

def moved(a: int, b: int):
    c = a
    a = (b * 31 + a) & 0xFFFF
    b = c
    return a, b, c

def rotated(a, n: int):
    a = ((a << 5) | (a >> 27)) & 0xFFFFFFFF
    return ((a << 13) & M64) | (a >> 51), n

def constants(a: int):
    x = -2
    y = x * a & 0xFFFF
    z = x + -5
    w = z << 3
    return x, y, z & 255, w ^ a, x >> 1

def big_constants(a):
    x = 0xFFFFFFFFFFFFFFFF
    y = x - 0xFFFFFFFFFFFFFFF0
    return x, y, (x * 3 + a) & 0xFFFFFFFF, x >> 60

def signs(a: int, b: int):
    return (a ^ b) >> 3, (a & b) >> 60, ((a | b) - a) & 0xFFFF

def shifted(a: int, n: int):
    return ((a << 3) + (n << 40)) & 0xFFFFFFFFFF

# Loops.

def fnv(data):
    h = 0xcbf29ce484222325
    for x in data:
        h ^= x & 255
        h = (h * 0x100000001b3) & 0xFFFFFFFFFFFFFFFF
    return h

def split_mix(s, n: int):
    out = []
    for i in range(n):
        s = (s + 0x9E3779B97F4A7C15) & M64
        z = s
        z = ((z ^ (z >> 30)) * 0xBF58476D1CE4E5B9) & M64
        z = ((z ^ (z >> 27)) * 0x94D049BB133111EB) & M64
        out.append(z ^ (z >> 31))
    return out, s

def xor_shift(x, n: int):
    for i in range(n):
        x ^= (x << 13) & 0xFFFFFFFFFFFFFFFF
        x ^= x >> 7
        x ^= (x << 17) & 0xFFFFFFFFFFFFFFFF
    return x

def digest(s: str, m: int):
    h = 0
    for c in s:
        h = (h * 1000003 ^ ord(c)) % m
    return h

def fib(n: int, a, b):
    for i in range(n):
        a, b = b, a + b
    return a

def factorial(n: int):
    r = 1
    for i in range(2, n + 1):
        r *= i
    return r

def powers(n: int, k: int):
    x, seen = 1, 0
    while n > 0:
        x = x * k + n
        if x > 1 << 100:
            seen += 1
            x //= 12345678901
        n -= 1
    return x, seen, -x, x == k, x & 1023, x % 97

def digits(x):
    out = []
    while x:
        x, r = divmod(x, 10)
        out.append(r)
    return out

def back_again(n: int):
    x = 3
    for i in range(n):
        x = x * x + i
        x -= x >> 5 << 5
        x *= 2 ** 62
        x //= 2 ** 61
    return x

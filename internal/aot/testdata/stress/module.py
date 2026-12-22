# Loops in the code of the module, whose variables are globals that functions
# change.
from rt import emit, oops, pure

counter = 0
scale = 2


def bump(n: int) -> int:
    global counter
    counter += n
    return counter


def scaled(x: int) -> int:
    return x * scale


def constant() -> int:
    return scale * 21


pure(constant)

total = 0
for i in range(20_000):
    total += i & 7
emit(total)

i = 0
while i < 5000:
    i += 1
    if i % 1000 == 0:
        scale += 1
    total += scaled(i)
    bump(1)
emit(total, counter, scale)

grid = []
for y in range(40):
    row = []
    for x in range(40):
        row.append(x * y % 7)
    grid.append(row)
emit(sum([sum(row) for row in grid]))

failures = 0
for i in range(2000):
    try:
        if i % 100 == 99:
            raise ValueError(i)
        total += 1000 // (i % 50)
    except ZeroDivisionError:
        failures += 1
        continue
    except ValueError as e:
        failures += e.args[0]
    finally:
        counter -= 1
    if failures > 10**9:
        break
else:
    emit("else", failures)
emit(total, counter)

for i in range(200):
    # From another type than the rest of the loop.
    scale = 0.5 if i % 2 else 3
    total += scaled(i)
emit(total)

x = 1
for i in range(100):
    x *= 3
emit(x)
try:
    for i in range(10):
        x = 10 // (7 - i)
except ZeroDivisionError as error:
    oops(error)
emit(x, i)

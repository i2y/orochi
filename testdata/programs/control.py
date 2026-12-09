# Control flow.
for i in range(3):
    if i == 1:
        continue
    print("for", i)
else:
    print("for done")
i = 0
while True:
    i += 1
    if i > 3:
        break
else:
    print("never")
print("while", i)
for x in []:
    pass
else:
    print("empty else")

def classify(n):
    if n < 0:
        return "negative"
    elif n == 0:
        return "zero"
    elif n < 10:
        return "small"
    else:
        return "large"

print([classify(n) for n in (-5, 0, 5, 50)])
print("yes" if 3 > 2 else "no", 0 or "default", 5 and 6, None or 0 or [])

def nested_loops():
    result = []
    for i in range(4):
        for j in range(4):
            if j > i:
                break
            if (i + j) % 2:
                continue
            result.append((i, j))
    return result

print(nested_loops())
total = 0
for a, (b, c) in [(1, (2, 3)), (4, (5, 6))]:
    total += a * b + c
print(total)
assert total == 31, "bad total"
try:
    assert total == 0, "total is %d" % total
except AssertionError as e:
    print("assert:", e)
del total
try:
    total
except NameError as e:
    print(e)

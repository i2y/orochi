import time

# Standalone form of pyperformance's spectral_norm benchmark.

def eval_a(i, j):
    return 1.0 / (((i + j) * (i + j + 1) // 2) + j + 1)


def eval_a_times_u(u):
    result = []
    n = len(u)
    for i in range(n):
        total = 0.0
        for j in range(n):
            total += eval_a(i, j) * u[j]
        result.append(total)
    return result


def eval_at_times_u(u):
    result = []
    n = len(u)
    for i in range(n):
        total = 0.0
        for j in range(n):
            total += eval_a(j, i) * u[j]
        result.append(total)
    return result


def eval_ata_times_u(u):
    return eval_at_times_u(eval_a_times_u(u))


n = 170
iterations = 10
u = [1.0] * n
v = [0.0] * n
start = time.perf_counter()
for _ in range(iterations):
    v = eval_ata_times_u(u)
    u = eval_ata_times_u(v)
vbv = 0.0
vv = 0.0
for i in range(n):
    vbv += u[i] * v[i]
    vv += v[i] * v[i]
answer = vbv / vv
elapsed = time.perf_counter() - start
if answer <= 0.0:
    print("impossible")
print(f"{elapsed * 1000:.3f}")

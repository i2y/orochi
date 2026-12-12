import time

# Standalone form of the fannkuch-redux permutation benchmark.

def fannkuch(n):
    count = list(range(1, n + 1))
    max_flips = 0
    m = n - 1
    r = n
    perm1 = list(range(n))

    while True:
        while r != 1:
            count[r - 1] = r
            r -= 1

        if perm1[0] != 0 and perm1[m] != m:
            perm = perm1[:]
            flips = 0
            k = perm[0]
            while k:
                perm[:k + 1] = perm[k::-1]
                flips += 1
                k = perm[0]
            if flips > max_flips:
                max_flips = flips

        while r != n:
            first = perm1.pop(0)
            perm1.insert(r, first)
            count[r] -= 1
            if count[r] > 0:
                break
            r += 1
        else:
            return max_flips


start = time.perf_counter()
answer = fannkuch(9)
elapsed = time.perf_counter() - start
if answer != 30:
    print("impossible")
print(f"{elapsed * 1000:.3f}")

import time

n = 100_000
start = time.perf_counter()
acc = 0
for i in range(n):
    s = "a" + str(i) + "b"
    t = "%s-%d" % (s, i)
    u = "{}:{}".format(t, i)
    v = f"{u};{i}"
    acc += len(v)
elapsed = time.perf_counter() - start
if acc < 0:
    print("impossible")
print(f"{elapsed * 1000:.3f}")

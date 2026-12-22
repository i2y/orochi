import time


def push(heap: list[tuple[int, int]], item: tuple[int, int]) -> None:
    heap.append(item)
    i = len(heap) - 1
    while i > 0:
        parent = (i - 1) // 2
        if heap[parent] <= item:
            break
        heap[i] = heap[parent]
        i = parent
    heap[i] = item


def pop(heap: list[tuple[int, int]]) -> tuple[int, int]:
    last = heap.pop()
    if not heap:
        return last
    smallest = heap[0]
    n = len(heap)
    i = 0
    child = 1
    while child < n:
        if child + 1 < n and heap[child + 1] < heap[child]:
            child += 1
        if heap[child] >= last:
            break
        heap[i] = heap[child]
        i = child
        child = 2 * i + 1
    heap[i] = last
    return smallest


def sift_down(values: list[int], i: int, n: int) -> None:
    x = values[i]
    while True:
        child = 2 * i + 1
        if child >= n:
            break
        if child + 1 < n and values[child + 1] > values[child]:
            child += 1
        if values[child] <= x:
            break
        values[i] = values[child]
        i = child
    values[i] = x


def heapsort(values: list[int]) -> None:
    n = len(values)
    for i in range(n // 2 - 1, -1, -1):
        sift_down(values, i, n)
    for end in range(n - 1, 0, -1):
        values[0], values[end] = values[end], values[0]
        sift_down(values, 0, end)


def shortest_paths(n: int) -> int:
    infinite = 1 << 60
    distance = [infinite] * n
    distance[0] = 0
    heap = [(0, 0)]
    while heap:
        d, node = pop(heap)
        if d > distance[node]:
            continue
        for k in range(1, 5):
            other = (node * k + 17 * k + 1) % n
            through = d + (node * 7 + k * 13) % 100 + 1
            if through < distance[other]:
                distance[other] = through
                push(heap, (through, other))
    total = 0
    for d in distance:
        if d < infinite:
            total += d
    return total


def shuffled(n: int, seed: int) -> list[int]:
    out = []
    for _ in range(n):
        seed = (seed * 48271) % 2147483647
        out.append(seed % 100_000)
    return out


start = time.perf_counter()
values = shuffled(40_000, 3)
expected = sorted(values)
heapsort(values)
result = (values == expected, values[100], shortest_paths(30_000))
elapsed = time.perf_counter() - start
if result != (True, 251, 645_029_951):
    print("wrong", result)
print(f"{elapsed * 1000:.3f}")

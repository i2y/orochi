import time


def flips(cards: list[int]) -> int:
    """How often the pile is turned until card 0 is on top."""
    pile = cards[:]
    n = 0
    while pile[0] != 0:
        top = pile[0]
        i, j = 0, top
        while i < j:
            pile[i], pile[j] = pile[j], pile[i]
            i += 1
            j -= 1
        n += 1
    return n


def next_permutation(items: list[int]) -> bool:
    i = len(items) - 2
    while i >= 0 and items[i] > items[i + 1]:
        i -= 1
    if i < 0:
        return False
    j = len(items) - 1
    while items[j] < items[i]:
        j -= 1
    items[i], items[j] = items[j], items[i]
    items[i + 1:] = items[:i:-1]
    return True


def inversions(items: list[int]) -> int:
    n = 0
    for i in range(len(items)):
        for j in range(i):
            if items[j] > items[i]:
                n += 1
    return n


def work() -> tuple[int, int, int]:
    cards = list(range(8))
    most = total = odd = 0
    while True:
        n = flips(cards)
        total += n
        if n > most:
            most = n
        if total % 16 == 0:
            odd += inversions(cards) & 1
        if not next_permutation(cards):
            return most, total, odd


start = time.perf_counter()
result = work()
elapsed = time.perf_counter() - start
if result != (22, 180_260, 3613):
    print("wrong", result)
print(f"{elapsed * 1000:.3f}")

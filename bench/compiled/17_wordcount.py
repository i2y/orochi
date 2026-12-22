import time

SYLLABLES = ["ka", "to", "mi", "ra", "ne", "so", "lu", "vi"]


def text(n: int, seed: int) -> str:
    words = []
    for i in range(n):
        seed = (seed * 48271) % 2147483647
        k = seed % 200
        word = SYLLABLES[k % 8] + SYLLABLES[k // 8 % 8]
        if k % 3 == 0:
            word = word.capitalize()
        if i % 11 == 10:
            word += "."
        words.append(word)
    return " ".join(words)


def count(source: str) -> dict[str, int]:
    counts: dict[str, int] = {}
    for word in source.split():
        word = word.strip(".,").lower()
        if word in counts:
            counts[word] += 1
        else:
            counts[word] = 1
    return counts


def letters(source: str) -> dict[str, int]:
    counts: dict[str, int] = {}
    for c in source:
        if c.isalpha():
            counts[c] = counts.get(c, 0) + 1
    return counts


def top(counts: dict[str, int], n: int) -> list[tuple[str, int]]:
    items = [(-k, word) for word, k in counts.items()]
    items.sort()
    return [(word, -k) for k, word in items[:n]]


def follows(source: str) -> int:
    after: dict[str, set[str]] = {}
    last = ""
    for word in source.split():
        if last:
            after.setdefault(last, set()).add(word)
        last = word
    most = 0
    for words in after.values():
        most = max(most, len(words))
    return most


start = time.perf_counter()
source = text(120_000, 3)
counts = count(source)
result = (len(source), len(counts), top(counts, 3), letters(source)["a"], follows(source))
elapsed = time.perf_counter() - start
if result != (610_908, 64, [("luka", 2480), ("kaka", 2445), ("mika", 2442)], 63848, 222):
    print("wrong", result)
print(f"{elapsed * 1000:.3f}")

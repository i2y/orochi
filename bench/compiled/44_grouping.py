import time
from collections import Counter, defaultdict
from operator import itemgetter


def make_sales(n: int) -> list[tuple[str, str, int]]:
    shops = ["north", "south", "east", "west", "centre"]
    goods = ["tea", "rice", "salt", "oil", "soap", "ink", "wool"]
    sales = []
    x = 19
    for _ in range(n):
        x = x * 48271 % 2147483647
        sales.append((shops[x % 5], goods[x // 5 % 7], x // 35 % 200))
    return sales


def by_shop(sales: list[tuple[str, str, int]]) -> dict[str, list[int]]:
    amounts = defaultdict(list)
    for shop, _, amount in sales:
        amounts[shop].append(amount)
    return amounts


def by_pair(sales: list[tuple[str, str, int]]) -> dict[tuple[str, str], int]:
    totals: defaultdict[tuple[str, str], int] = defaultdict(int)
    for shop, good, amount in sales:
        totals[shop, good] += amount
    return totals


def median(values: list[int]) -> int:
    return sorted(values)[len(values) // 2]


def work() -> tuple[int, str, str, int]:
    sales = make_sales(80_000)
    medians = sum(median(values) for values in by_shop(sales).values())
    totals = by_pair(sales)
    best = sorted(totals.items(), key=lambda item: (-item[1], item[0]))[0][0]
    popular = Counter(good for _, good, _ in sales).most_common(1)[0][0]
    largest = sorted(sales, key=itemgetter(2, 0, 1), reverse=True)
    places = sum(i for i, sale in enumerate(largest) if sale[1] == popular)
    return medians, "-".join(best), popular, places


start = time.perf_counter()
result = work()
elapsed = time.perf_counter() - start
if result != (492, "east-oil", "oil", 466_359_092):
    print("wrong", result)
print(f"{elapsed * 1000:.3f}")

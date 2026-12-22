import time
from dataclasses import dataclass


@dataclass
class Order:
    ident: int
    customer: str
    price: float
    quantity: int
    express: bool = False

    def total(self) -> float:
        cost = self.price * self.quantity
        if self.express:
            cost += 9.5
        return cost


@dataclass(order=True)
class Ranked:
    score: float
    ident: int


def orders(n: int) -> list[Order]:
    out = []
    seed = 17
    for i in range(n):
        seed = (seed * 48271) % 2147483647
        out.append(Order(i, f"c{seed % 50}", (seed % 9999) / 100.0, seed % 7 + 1, seed % 10 == 0))
    return out


def by_customer(items: list[Order]) -> dict[str, float]:
    totals: dict[str, float] = {}
    for order in items:
        totals[order.customer] = totals.get(order.customer, 0.0) + order.total()
    return totals


def ranking(items: list[Order]) -> list[Ranked]:
    ranked = [Ranked(order.total(), order.ident) for order in items]
    ranked.sort()
    return ranked


def discount(items: list[Order], limit: float) -> int:
    changed = 0
    for order in items:
        if order.total() > limit:
            order.price *= 0.9
            changed += 1
    return changed


start = time.perf_counter()
items = orders(50_000)
items.sort(key=lambda order: (order.customer, -order.price))
changed = discount(items, 300.0)
ranked = ranking(items[:15_000])
totals = by_customer(items)
result = (items[0].ident, changed, ranked[0].ident, ranked[-1].score, len(totals), sum(totals.values()))
elapsed = time.perf_counter() - start
if result != (33441, 12331, 49938, 636.224, 50, 9511202.05):
    print("wrong", result)
print(f"{elapsed * 1000:.3f}")

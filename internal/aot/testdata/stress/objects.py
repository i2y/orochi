# Objects whose attributes have a relation between any two method calls.
from dataclasses import dataclass

from rt import emit, invariants, pure


class Account:
    rate = 3

    def __init__(self, balance: int) -> None:
        self.balance = balance
        self.moves = 0

    def deposit(self, amount: int) -> int:
        self.balance += amount
        self.moves += 1
        return self.balance

    def bonus(self) -> int:
        return self.rate * self.moves


class Premium(Account):
    rate = 5

    def __init__(self, balance: int, limit: int) -> None:
        super().__init__(balance)
        self.limit = limit

    def deposit(self, amount: int) -> int:
        return super().deposit(amount + 1)

    def bonus(self) -> int:
        return super().bonus() + self.limit


class Point:
    __slots__ = ("x", "y")

    def __init__(self, x: float, y: float) -> None:
        self.x = x
        self.y = y

    def __add__(self, other: "Point") -> "Point":
        return Point(self.x + other.x, self.y + other.y)

    def __eq__(self, other: object) -> bool:
        return isinstance(other, Point) and self.x == other.x and self.y == other.y

    @property
    def sum(self) -> float:
        return self.x + self.y


@dataclass
class Item:
    name: str
    weight: float
    count: int = 1

    def total(self) -> float:
        return self.weight * self.count


class Node:
    def __init__(self, value: int, next: "Node | None") -> None:
        self.value = value
        self.next = next


def transfer(source: Account, target: Account, n: int) -> int:
    both = source.balance + target.balance
    for i in range(n):
        source.deposit(-i)
        target.deposit(i)
    return both


def walk(n: int) -> Point:
    p = Point(0.0, 0.0)
    step = Point(0.5, -0.5)
    for _ in range(n):
        p = p + step
    return p


def build(n: int) -> Node | None:
    node = None
    for i in range(n):
        node = Node(i, node)
    return node


def length(node: Node | None) -> tuple[int, int]:
    n = 0
    total = 0
    while node is not None:
        total += node.value
        n += 1
        node = node.next
    return n, total


def weigh(items: list[Item]) -> float:
    total = 0.0
    for item in items:
        item.count += 1
        total += item.total()
    return total


def once() -> float:
    return walk(10).sum


pure(once)
invariants(
    walk=lambda v: v["p"].x == -v["p"].y,
    length=lambda v: v["n"] >= 0 and v["total"] >= 0,
)

accounts = [Account(100), Premium(100, 7), Account(5)]
for round in range(30):
    for i in range(len(accounts)):
        transfer(accounts[i], accounts[i - 1], 30 + round)
for account in accounts:
    emit(account, account.bonus())
emit(walk(5000), walk(4) == Point(2.0, -2.0))
emit(length(build(5000)))
items = [Item(f"item{i}", i * 0.25) for i in range(50)]
for _ in range(60):
    weight = weigh(items)
emit(weight, items[7])

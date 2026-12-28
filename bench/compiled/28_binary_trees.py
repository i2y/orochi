import time


class Tree:
    def __init__(self, value: int, left: "Tree | None", right: "Tree | None") -> None:
        self.value = value
        self.left = left
        self.right = right


def balanced(low: int, high: int) -> Tree | None:
    if low >= high:
        return None
    middle = (low + high) // 2
    return Tree(middle, balanced(low, middle), balanced(middle + 1, high))


def total(tree: Tree | None) -> int:
    if tree is None:
        return 0
    return tree.value + total(tree.left) + total(tree.right)


def height(tree: Tree | None) -> int:
    if tree is None:
        return 0
    return 1 + max(height(tree.left), height(tree.right))


def mirrored(tree: Tree | None) -> Tree | None:
    if tree is None:
        return None
    return Tree(tree.value, mirrored(tree.right), mirrored(tree.left))


def leftmost(tree: Tree) -> int:
    while tree.left is not None:
        tree = tree.left
    return tree.value


def work() -> tuple[int, int, int]:
    kept = balanced(0, 40_000)
    assert kept is not None
    short_lived = 0
    for n in range(1, 3_600):
        short_lived += total(balanced(0, n % 97))
    other = mirrored(kept)
    assert other is not None
    return total(kept) + leftmost(other), height(other), short_lived


start = time.perf_counter()
result = work()
elapsed = time.perf_counter() - start
if result != (800_019_999, 16, 5_455_445):
    print("wrong", result)
print(f"{elapsed * 1000:.3f}")

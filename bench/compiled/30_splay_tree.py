import time


class Entry:
    def __init__(self, key: int, value: str) -> None:
        self.key = key
        self.value = value
        self.left: Entry | None = None
        self.right: Entry | None = None


class SplayTree:
    """A map whose last used key is at the root."""

    def __init__(self) -> None:
        self.root: Entry | None = None

    def splay(self, key: int) -> None:
        node = self.root
        if node is None:
            return
        # The nodes below and above key hang on the right of smaller and on
        # the left of larger, which begin as one empty entry.
        ends = smaller = larger = Entry(0, "")
        while True:
            if key < node.key:
                child = node.left
                if child is None:
                    break
                if key < child.key:
                    node.left = child.right
                    child.right = node
                    node = child
                    if node.left is None:
                        break
                larger.left = node
                larger = node
                node = node.left
            elif key > node.key:
                child = node.right
                if child is None:
                    break
                if key > child.key:
                    node.right = child.left
                    child.left = node
                    node = child
                    if node.right is None:
                        break
                smaller.right = node
                smaller = node
                node = node.right
            else:
                break
        smaller.right = node.left
        larger.left = node.right
        node.left = ends.right
        node.right = ends.left
        self.root = node

    def __setitem__(self, key: int, value: str) -> None:
        self.splay(key)
        root = self.root
        if root is not None and root.key == key:
            root.value = value
            return
        new = Entry(key, value)
        if root is not None:
            if key < root.key:
                new.left, new.right = root.left, root
                root.left = None
            else:
                new.left, new.right = root, root.right
                root.right = None
        self.root = new

    def get(self, key: int) -> str | None:
        self.splay(key)
        root = self.root
        if root is None or root.key != key:
            return None
        return root.value

    def remove(self, key: int) -> bool:
        self.splay(key)
        root = self.root
        if root is None or root.key != key:
            return False
        if root.left is None:
            self.root = root.right
        else:
            right = root.right
            self.root = root.left
            self.splay(key)
            self.root.right = right
        return True


def work() -> tuple[int, int, int]:
    tree = SplayTree()
    recent = [0] * 1000
    x = 5
    hits = removed = letters = 0
    for turn in range(30_000):
        x = x * 48271 % 2147483647
        key = x % 5_000
        tree[key] = "even" if key % 2 == 0 else "odd"
        old = recent[turn % 1000]
        recent[turn % 1000] = key
        if tree.remove(old):
            removed += 1
        value = tree.get((key * 7) % 5_000)
        if value is not None:
            hits += 1
            letters += len(value)
    return hits, removed, letters


start = time.perf_counter()
result = work()
elapsed = time.perf_counter() - start
if result != (4911, 24356, 17204):
    print("wrong", result)
print(f"{elapsed * 1000:.3f}")

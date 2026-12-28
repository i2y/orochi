import time

RED = True
BLACK = False


class Node:
    def __init__(self, key: int, count: int, parent: "Node | None") -> None:
        self.key = key
        self.count = count
        self.color = RED
        self.parent = parent
        self.left: Node | None = None
        self.right: Node | None = None


class RedBlackTree:
    def __init__(self) -> None:
        self.root: Node | None = None
        self.size = 0

    def find(self, key: int) -> Node | None:
        node = self.root
        while node is not None and node.key != key:
            node = node.left if key < node.key else node.right
        return node

    def rotate_left(self, node: Node) -> None:
        up = node.right
        assert up is not None
        node.right = up.left
        if up.left is not None:
            up.left.parent = node
        self.replace(node, up)
        up.left = node
        node.parent = up

    def rotate_right(self, node: Node) -> None:
        up = node.left
        assert up is not None
        node.left = up.right
        if up.right is not None:
            up.right.parent = node
        self.replace(node, up)
        up.right = node
        node.parent = up

    def replace(self, node: Node, other: Node) -> None:
        parent = node.parent
        other.parent = parent
        if parent is None:
            self.root = other
        elif parent.left is node:
            parent.left = other
        else:
            parent.right = other

    def add(self, key: int) -> None:
        parent = None
        node = self.root
        while node is not None:
            if key == node.key:
                node.count += 1
                return
            parent = node
            node = node.left if key < node.key else node.right
        new = Node(key, 1, parent)
        self.size += 1
        if parent is None:
            self.root = new
        elif key < parent.key:
            parent.left = new
        else:
            parent.right = new
        self.repair(new)

    def repair(self, node: Node) -> None:
        while True:
            parent = node.parent
            if parent is None:
                node.color = BLACK
                return
            if parent.color == BLACK:
                return
            grand = parent.parent
            assert grand is not None
            uncle = grand.right if grand.left is parent else grand.left
            if uncle is not None and uncle.color == RED:
                parent.color = uncle.color = BLACK
                grand.color = RED
                node = grand
                continue
            if grand.left is parent:
                if parent.right is node:
                    self.rotate_left(parent)
                    parent = node
                self.rotate_right(grand)
            else:
                if parent.left is node:
                    self.rotate_right(parent)
                    parent = node
                self.rotate_left(grand)
            parent.color = BLACK
            grand.color = RED
            return


def black_height(node: Node | None) -> int:
    if node is None:
        return 1
    left = black_height(node.left)
    if left != black_height(node.right):
        return -1
    return left + (node.color == BLACK)


def work() -> tuple[int, int, int]:
    tree = RedBlackTree()
    x = 11
    for _ in range(60_000):
        x = x * 48271 % 2147483647
        tree.add(x % 40_000)
    counted = 0
    for key in range(40_000):
        node = tree.find(key)
        if node is not None:
            counted += node.count * (key % 10)
    return tree.size, counted, black_height(tree.root)


start = time.perf_counter()
result = work()
elapsed = time.perf_counter() - start
if result != (31143, 270_768, 10):
    print("wrong", result)
print(f"{elapsed * 1000:.3f}")

import heapq
import time


class Symbol:
    def __init__(self, char: str, left: "Symbol | None", right: "Symbol | None") -> None:
        self.char = char
        self.left = left
        self.right = right


def make_text(n: int) -> str:
    x = 31
    out = []
    for _ in range(n):
        x = x * 48271 % 2147483647
        a = x % 26
        b = x // 26 % 26
        out.append("etaoinshrdlucmfwypvbgkjqxz"[min(a, b)] if x % 6 else " ")
    return "".join(out)


def code_tree(text: str) -> Symbol:
    counts: dict[str, int] = {}
    for char in text:
        counts[char] = counts.get(char, 0) + 1
    order = 0
    heap = []
    for char in sorted(counts):
        heapq.heappush(heap, (counts[char], order, Symbol(char, None, None)))
        order += 1
    while len(heap) > 1:
        n, _, left = heapq.heappop(heap)
        m, _, right = heapq.heappop(heap)
        heapq.heappush(heap, (n + m, order, Symbol("", left, right)))
        order += 1
    return heap[0][2]


def assign(node: Symbol, code: str, codes: dict[str, str]) -> None:
    if node.left is None or node.right is None:
        codes[node.char] = code
        return
    assign(node.left, code + "0", codes)
    assign(node.right, code + "1", codes)


def decode(bits: str, root: Symbol) -> str:
    out = []
    node = root
    for bit in bits:
        node = node.left if bit == "0" else node.right
        if node.left is None:
            out.append(node.char)
            node = root
    return "".join(out)


def work() -> tuple[int, int, bool]:
    text = make_text(200_000)
    root = code_tree(text)
    codes: dict[str, str] = {}
    assign(root, "", codes)
    bits = "".join([codes[char] for char in text])
    return len(codes), len(bits), decode(bits, root) == text


start = time.perf_counter()
result = work()
elapsed = time.perf_counter() - start
if result != (27, 873_763, True):
    print("wrong", result)
print(f"{elapsed * 1000:.3f}")

import time


class Board:
    def __init__(self) -> None:
        self.cells = [0] * 81
        self.rows = [0] * 9
        self.columns = [0] * 9
        self.boxes = [0] * 9
        self.tries = 0

    def put(self, place: int, digit: int) -> None:
        bit = 1 << digit
        row, column = divmod(place, 9)
        self.cells[place] = digit
        self.rows[row] |= bit
        self.columns[column] |= bit
        self.boxes[row // 3 * 3 + column // 3] |= bit

    def take(self, place: int) -> None:
        bit = 1 << self.cells[place]
        row, column = divmod(place, 9)
        self.cells[place] = 0
        self.rows[row] ^= bit
        self.columns[column] ^= bit
        self.boxes[row // 3 * 3 + column // 3] ^= bit

    def tightest(self) -> tuple[int, int]:
        """The empty cell with the fewest digits left, and their bits."""
        best, best_free, fewest = -1, 0, 10
        for place in range(81):
            if self.cells[place]:
                continue
            row, column = divmod(place, 9)
            free = 1022 & ~(self.rows[row] | self.columns[column] | self.boxes[row // 3 * 3 + column // 3])
            n = free.bit_count()
            if n < fewest:
                best, best_free, fewest = place, free, n
                if n <= 1:
                    break
        return best, best_free

    def solve(self) -> bool:
        place, free = self.tightest()
        if place < 0:
            return True
        for digit in range(1, 10):
            if free >> digit & 1:
                self.tries += 1
                self.put(place, digit)
                if self.solve():
                    return True
                self.take(place)
        return False


def puzzle(seed: int, clues: int) -> Board:
    """A solved pattern, of which only some cells are left."""
    board = Board()
    x = seed
    places = list(range(81))
    for i in range(80, 0, -1):
        x = x * 48271 % 2147483647
        j = x % (i + 1)
        places[i], places[j] = places[j], places[i]
    for place in places[:clues]:
        row, column = divmod(place, 9)
        board.put(place, (row * 3 + row // 3 + column + seed) % 9 + 1)
    return board


def work() -> tuple[int, int, int]:
    solved = tries = checksum = 0
    for seed in range(1, 151):
        board = puzzle(seed, 26)
        solved += board.solve()
        tries += board.tries
        for i, digit in enumerate(board.cells):
            checksum += digit * (i % 10)
    return solved, tries, checksum


start = time.perf_counter()
result = work()
elapsed = time.perf_counter() - start
if result != (150, 17862, 270_630):
    print("wrong", result)
print(f"{elapsed * 1000:.3f}")

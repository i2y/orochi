import time


def next_grid(grid: list[list[int]]) -> list[list[int]]:
    height = len(grid)
    width = len(grid[0])
    new = []
    for y in range(height):
        above = grid[y - 1]
        row = grid[y]
        below = grid[(y + 1) % height]
        cells = []
        for x in range(width):
            left = x - 1
            right = (x + 1) % width
            near = (above[left] + above[x] + above[right] + row[left] + row[right]
                    + below[left] + below[x] + below[right])
            cells.append(1 if near == 3 or near == 2 and row[x] else 0)
        new.append(cells)
    return new


def next_cells(alive: set[tuple[int, int]]) -> set[tuple[int, int]]:
    near: dict[tuple[int, int], int] = {}
    for x, y in alive:
        for dx in (-1, 0, 1):
            for dy in (-1, 0, 1):
                if dx or dy:
                    cell = (x + dx, y + dy)
                    near[cell] = near.get(cell, 0) + 1
    return {cell for cell, n in near.items() if n == 3 or n == 2 and cell in alive}


def work() -> tuple[int, int]:
    grid = [[(x * x + 3 * y * x + y) % 5 // 3 for x in range(64)] for y in range(48)]
    for _ in range(130):
        grid = next_grid(grid)
    alive = {(1, 0), (3, 1), (0, 2), (1, 2), (4, 2), (5, 2), (6, 2)}  # the acorn
    for _ in range(250):
        alive = next_cells(alive)
    return sum(sum(row) for row in grid), len(alive)


start = time.perf_counter()
result = work()
elapsed = time.perf_counter() - start
if result != (276, 149):
    print("wrong", result)
print(f"{elapsed * 1000:.3f}")

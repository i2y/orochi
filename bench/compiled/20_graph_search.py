import time


def wall(x: int, y: int) -> bool:
    return (x * 73 + y * 151) * 31 % 101 < 25


def grid_graph(width: int, height: int) -> dict[int, list[int]]:
    graph: dict[int, list[int]] = {}
    for y in range(height):
        for x in range(width):
            node = y * width + x
            if wall(x, y):
                continue
            edges = []
            for dx, dy in ((1, 0), (0, 1), (-1, 0), (0, -1)):
                nx = x + dx
                ny = y + dy
                if 0 <= nx < width and 0 <= ny < height and not wall(nx, ny):
                    edges.append(ny * width + nx)
            graph[node] = edges
    return graph


def breadth_first(graph: dict[int, list[int]], source: int) -> dict[int, int]:
    distance = {source: 0}
    frontier = [source]
    while frontier:
        following = []
        for node in frontier:
            d = distance[node] + 1
            for other in graph[node]:
                if other not in distance:
                    distance[other] = d
                    following.append(other)
        frontier = following
    return distance


def components(graph: dict[int, list[int]]) -> list[int]:
    seen = set()
    sizes = []
    for node in graph:
        if node in seen:
            continue
        stack = [node]
        seen.add(node)
        size = 0
        while stack:
            current = stack.pop()
            size += 1
            for other in graph[current]:
                if other not in seen:
                    seen.add(other)
                    stack.append(other)
        sizes.append(size)
    return sizes


def farthest(distance: dict[int, int]) -> tuple[int, int]:
    best = -1
    where = -1
    for node, d in distance.items():
        if d > best:
            best = d
            where = node
    return best, where


start = time.perf_counter()
graph = grid_graph(300, 250)
reached = []
for source in range(0, 30_000, 7000):
    if source in graph:
        distance = breadth_first(graph, source)
        reached.append((len(distance), farthest(distance)))
sizes = components(graph)
result = (len(graph), len(sizes), max(sizes), reached)
elapsed = time.perf_counter() - start
if result != (56435, 2, 56430, [(56430, (584, 74996)), (56430, (699, 74996)), (56430, (508, 74996))]):
    print("wrong", result)
print(f"{elapsed * 1000:.3f}")

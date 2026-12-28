import time


def make_friends(people: int, links: int) -> list[set[int]]:
    friends: list[set[int]] = [set() for _ in range(people)]
    x = 7
    for _ in range(links):
        x = x * 48271 % 2147483647
        a = x % people
        b = x // people % people
        if a != b:
            friends[a].add(b)
            friends[b].add(a)
    return friends


def triangles(friends: list[set[int]]) -> int:
    n = 0
    for a, near in enumerate(friends):
        for b in near:
            if b > a:
                n += len(near & friends[b])
    return n // 3


def groups(friends: list[set[int]]) -> int:
    unseen = set(range(len(friends)))
    n = 0
    while unseen:
        todo = {unseen.pop()}
        while todo:
            person = todo.pop()
            new = friends[person] & unseen
            unseen -= new
            todo |= new
        n += 1
    return n


def suggestions(friends: list[set[int]]) -> int:
    total = 0
    for person, near in enumerate(friends):
        further: set[int] = set()
        for other in near:
            further |= friends[other]
        further -= near
        further.discard(person)
        total += len(further)
    return total


def work() -> tuple[int, int, int]:
    friends = make_friends(3_000, 24_000)
    sparse = make_friends(6_000, 5_000)
    return triangles(friends), groups(sparse), suggestions(friends)


start = time.perf_counter()
result = work()
elapsed = time.perf_counter() - start
if result != (702, 1432, 725_892):
    print("wrong", result)
print(f"{elapsed * 1000:.3f}")

# Structural pattern matching.
def describe(x):
    match x:
        case 0:
            return "zero"
        case int(n) if n < 0:
            return f"negative {n}"
        case int() | float():
            return "number"
        case "hello" | "hi":
            return "greeting"
        case str(s):
            return f"string {s!r}"
        case [x, y]:
            return f"pair {x} {y}"
        case [first, *rest]:
            return f"list starting {first} with {len(rest)} more"
        case {"type": "point", "x": px, "y": py}:
            return f"point {px},{py}"
        case {"type": t, **others}:
            return f"typed {t} {sorted(others)}"
        case Point(x=0, y=0):
            return "origin"
        case Point(x=px, y=py):
            return f"Point {px} {py}"
        case None:
            return "none"
        case _:
            return "other"

class Point:
    __match_args__ = ("x", "y")
    def __init__(self, x, y):
        self.x, self.y = x, y

for value in [0, -3, 4.5, "hi", "abc", [1, 2], [1, 2, 3], {"type": "point", "x": 1, "y": 2},
              {"type": "circle", "r": 1, "c": 0}, Point(0, 0), Point(1, 2), None, object]:
    print(describe(value))

match Point(3, 4):
    case Point(a, b):
        print("positional", a, b)

match (1, (2, 3)):
    case (a, (b, c)) as whole:
        print(a, b, c, whole)

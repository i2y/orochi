import time

KEYWORDS = {"let", "in", "if", "then", "else"}


def program(n: int) -> str:
    lines = []
    for i in range(n):
        lines.append(f"let x{i} = (y{i % 7} + {i * 37 % 1000}) * 2.5 - f(x{i - 1}, {i}) in")
        if i % 5 == 0:
            lines.append(f"if x{i} >= {i} then x{i} else -x{i} # check {i}")
    return "\n".join(lines)


def tokenize(source: str) -> list[tuple[str, str, int]]:
    tokens = []
    i = 0
    line = 1
    n = len(source)
    while i < n:
        c = source[i]
        if c == "\n":
            line += 1
            i += 1
        elif c == " ":
            i += 1
        elif c == "#":
            while i < n and source[i] != "\n":
                i += 1
        elif c.isalpha():
            j = i + 1
            while j < n and source[j].isalnum():
                j += 1
            word = source[i:j]
            tokens.append(("keyword" if word in KEYWORDS else "name", word, line))
            i = j
        elif "0" <= c <= "9":
            j = i + 1
            while j < n and ("0" <= source[j] <= "9" or source[j] == "."):
                j += 1
            tokens.append(("number", source[i:j], line))
            i = j
        elif source[i : i + 2] in (">=", "<=", "=="):
            tokens.append(("op", source[i : i + 2], line))
            i += 2
        else:
            tokens.append(("op", c, line))
            i += 1
    return tokens


def summary(tokens: list[tuple[str, str, int]]) -> str:
    out = ""
    total = 0.0
    kinds: dict[str, int] = {}
    for kind, text, line in tokens:
        kinds[kind] = kinds.get(kind, 0) + 1
        if kind == "number":
            total += float(text)
        if line % 5000 == 1:
            out += text[0]
    for kind in sorted(kinds):
        out += f" {kind}={kinds[kind]}"
    return f"{out} {total:.1f}"


start = time.perf_counter()
result = summary(tokenize(program(12_000)))
elapsed = time.perf_counter() - start
if result != "lx=(y+0)*2-f(x-1,0)ilx=(y+1)*2-f(x,4)ilx=(y+3)*2-f(x,8)i keyword=31200 name=55200 number=38401 op=112801 92412001.0":
    print("wrong", repr(result))
print(f"{elapsed * 1000:.3f}")

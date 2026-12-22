import time


class ParseError(Exception):
    pass


class Parser:
    """A parser of JSON by recursive descent."""

    def __init__(self, text: str) -> None:
        self.text = text
        self.pos = 0

    def space(self) -> str:
        """Skips white space and returns the next character, or ""."""
        text = self.text
        i = self.pos
        while i < len(text) and text[i] in " \n\t\r":
            i += 1
        self.pos = i
        return text[i] if i < len(text) else ""

    def expect(self, c: str) -> None:
        if self.space() != c:
            raise ParseError(f"{c!r} expected at {self.pos}")
        self.pos += 1

    def value(self) -> object:
        c = self.space()
        if c == "{":
            return self.object()
        if c == "[":
            return self.array()
        if c == '"':
            return self.string()
        if c == "-" or "0" <= c <= "9":
            return self.number()
        for word, value in (("true", True), ("false", False), ("null", None)):
            if self.text.startswith(word, self.pos):
                self.pos += len(word)
                return value
        raise ParseError(f"a value expected at {self.pos}")

    def object(self) -> dict[str, object]:
        out: dict[str, object] = {}
        self.expect("{")
        if self.space() == "}":
            self.pos += 1
            return out
        while True:
            self.space()
            key = self.string()
            self.expect(":")
            out[key] = self.value()
            if self.space() != ",":
                break
            self.pos += 1
        self.expect("}")
        return out

    def array(self) -> list[object]:
        out: list[object] = []
        self.expect("[")
        if self.space() == "]":
            self.pos += 1
            return out
        while True:
            out.append(self.value())
            if self.space() != ",":
                break
            self.pos += 1
        self.expect("]")
        return out

    def string(self) -> str:
        self.expect('"')
        text = self.text
        i = self.pos
        out = ""
        start = i
        while text[i] != '"':
            if text[i] == "\\":
                out += text[start:i]
                c = text[i + 1]
                out += "\n" if c == "n" else "\t" if c == "t" else c
                i += 2
                start = i
            else:
                i += 1
        self.pos = i + 1
        return out + text[start:i]

    def number(self) -> int | float:
        text = self.text
        start = i = self.pos
        real = False
        while i < len(text) and ("0" <= text[i] <= "9" or text[i] in "+-.eE"):
            if text[i] in ".eE":
                real = True
            i += 1
        self.pos = i
        return float(text[start:i]) if real else int(text[start:i])


def document(n: int) -> str:
    rows = []
    for i in range(n):
        rows.append(
            f'{{"id": {i}, "name": "user {i % 97}\\n", "score": {i * 0.25 - 3}, '
            f'"tags": ["a{i % 5}", "b", []], "active": {"true" if i % 3 else "false"}, "next": null}}'
        )
    return '{"rows": [\n' + ",\n".join(rows) + "\n]}"


def measure(value: object, depth: int) -> tuple[int, int, float]:
    """The number of values, the greatest depth and the sum of the numbers."""
    count = 1
    deepest = depth
    total = 0.0
    if isinstance(value, dict):
        items = list(value.values())
    elif isinstance(value, list):
        items = value
    else:
        if isinstance(value, (int, float)) and not isinstance(value, bool):
            total += value
        return count, deepest, total
    for item in items:
        n, d, t = measure(item, depth + 1)
        count += n
        deepest = max(deepest, d)
        total += t
    return count, deepest, total


start = time.perf_counter()
result = measure(Parser(document(5000)).value(), 0)
elapsed = time.perf_counter() - start
if result != (50002, 4, 15606875.0):
    print("wrong", result)
print(f"{elapsed * 1000:.3f}")

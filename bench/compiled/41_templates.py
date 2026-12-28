import time


class Text:
    def __init__(self, text: str) -> None:
        self.text = text

    def render(self, values: dict[str, str], rows: list[dict[str, str]]) -> str:
        return self.text


class Name:
    def __init__(self, name: str, upper: bool) -> None:
        self.name = name
        self.upper = upper

    def render(self, values: dict[str, str], rows: list[dict[str, str]]) -> str:
        value = values.get(self.name, "")
        if self.upper:
            value = value.upper()
        return value.replace("&", "&amp;").replace("<", "&lt;")


class Each:
    def __init__(self, body: "list[Text | Name | Each]") -> None:
        self.body = body

    def render(self, values: dict[str, str], rows: list[dict[str, str]]) -> str:
        out = []
        for row in rows:
            for part in self.body:
                out.append(part.render(row, rows))
        return "".join(out)


def parse(source: str) -> "list[Text | Name | Each]":
    parts: list[Text | Name | Each] = []
    outer = parts
    at = 0
    while True:
        begin = source.find("{{", at)
        if begin < 0:
            parts.append(Text(source[at:]))
            return outer
        if begin > at:
            parts.append(Text(source[at:begin]))
        end = source.index("}}", begin)
        tag = source[begin + 2:end].strip()
        at = end + 2
        if tag == "each":
            body: list[Text | Name | Each] = []
            parts.append(Each(body))
            parts = body
        elif tag == "end":
            parts = outer
        elif tag.endswith("|upper"):
            parts.append(Name(tag[:-6], True))
        else:
            parts.append(Name(tag, False))


PAGE = """<h1>{{ title|upper }}</h1>
<p>{{ intro }}</p>
<ul>{{ each }}
  <li id="{{ id }}">{{ name }}: {{ price }} ({{ note|upper }})</li>{{ end }}
</ul>
<p>{{ missing }}{{ title }}</p>
"""


def work() -> tuple[int, int]:
    rows = [{"id": str(i), "name": f"item <{i * 7919 % 1000}>", "price": f"{i * 3.25:.2f}",
             "note": "new & used" if i % 3 else "sold"} for i in range(60)]
    length = lines = 0
    for turn in range(1_200):
        page = "".join([part.render({"title": f"page {turn}", "intro": "a < b & c"}, rows)
                        for part in parse(PAGE)])
        length += len(page)
        lines += page.count("\n") + page.count("&lt;")
    return length, lines


start = time.perf_counter()
result = work()
elapsed = time.perf_counter() - start
if result != (3_955_380, 151_200):
    print("wrong", result)
print(f"{elapsed * 1000:.3f}")

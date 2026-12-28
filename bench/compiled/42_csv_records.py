import time


def split_record(line: str) -> list[str]:
    if '"' not in line:
        return line.split(",")
    fields = []
    field = []
    quoted = False
    i = 0
    while i < len(line):
        char = line[i]
        if quoted:
            if char != '"':
                field.append(char)
            elif i + 1 < len(line) and line[i + 1] == '"':
                field.append('"')
                i += 1
            else:
                quoted = False
        elif char == '"':
            quoted = True
        elif char == ",":
            fields.append("".join(field))
            field = []
        else:
            field.append(char)
        i += 1
    fields.append("".join(field))
    return fields


class City:
    def __init__(self, name: str) -> None:
        self.name = name
        self.orders = 0
        self.total = 0.0
        self.largest = 0.0

    def add(self, amount: float) -> None:
        self.orders += 1
        self.total += amount
        if amount > self.largest:
            self.largest = amount


def make_table(n: int) -> str:
    cities = ["Kyoto", "Lyon", '"Washington, D.C."', "Quito", '"the ""Big Apple"""', "Accra"]
    lines = ["id,city,quantity,price"]
    x = 13
    for i in range(n):
        x = x * 48271 % 2147483647
        lines.append(f"{i},{cities[x % 6]},{x // 7 % 9 + 1},{x // 64 % 10_000 / 100:.2f}")
    return "\n".join(lines)


def summary(table: str) -> str:
    cities: dict[str, City] = {}
    for number, line in enumerate(table.splitlines()):
        if number == 0:
            continue
        _, name, quantity, price = split_record(line)
        city = cities.get(name)
        if city is None:
            city = cities[name] = City(name)
        city.add(int(quantity) * float(price))
    out = []
    for name in sorted(cities):
        city = cities[name]
        out.append(f"{name}: {city.orders} {city.total:.2f} {city.largest:.2f}")
    return "; ".join(out)


EXPECTED = (
    'Accra: 10150 2644006.15 899.82; '
    'Kyoto: 9898 2432368.82 898.92; '
    'Lyon: 9785 2465487.95 898.83; '
    'Quito: 10143 2461551.60 899.55; '
    'Washington, D.C.: 10105 2590177.67 899.64; '
    'the "Big Apple": 9919 2460446.86 899.82'
)

start = time.perf_counter()
result = summary(make_table(60_000))
elapsed = time.perf_counter() - start
if result != EXPECTED:
    print("wrong", result)
print(f"{elapsed * 1000:.3f}")

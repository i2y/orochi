"""The methods of str."""


def m_tests(s: str) -> int:
    return (s.isalpha() + 2 * s.isalnum() + 4 * s.isdigit() + 8 * s.isdecimal() + 16 * s.isnumeric() + 32 * s.isspace()
            + 64 * s.isupper() + 128 * s.islower() + 256 * s.istitle() + 512 * s.isprintable() + 1024 * s.isidentifier() + 2048 * s.isascii())


def m_count_tests(s: str) -> int:
    n = 0
    for c in s:
        if c.isalpha():
            n += 1
        elif c.isdigit():
            n += 100
        elif c.isspace():
            n += 10000
    return n


def m_upper(s: str) -> str:
    return s.upper()


def m_cases(s: str) -> str:
    return s.lower() + '|' + s.title() + '|' + s.capitalize() + '|' + s.casefold() + '|' + s.swapcase()


def m_strip(s: str) -> str:
    return s.strip() + '|' + s.lstrip() + '|' + s.rstrip()


def m_strip_none(s: str) -> str:
    return s.strip(None)


def m_strip_chars(s: str, chars: str) -> str:
    return s.strip(chars) + '|' + s.lstrip(chars) + '|' + s.rstrip(chars)


def m_strip_same(s: str) -> bool:
    return s.strip() is s


def m_starts(s: str, t: str) -> bool:
    return s.startswith(t)


def m_ends(s: str, t: str) -> bool:
    return s.endswith(t)


def m_starts_at(s: str, t: str, i: int) -> bool:
    return s.startswith(t, i) or s.endswith(t, None, i)


def m_starts_constant(s: str) -> int:
    if s.startswith('ab'):
        return 1
    if s.endswith('c'):
        return 2
    return 3


def m_find(s: str, t: str) -> int:
    return s.find(t) * 1000 + s.rfind(t)


def m_find_at(s: str, t: str, i: int) -> int:
    return s.find(t, i) * 10000 + s.rfind(t, 0, i) * 100 + s.find(t, i, -1)


def m_index(s: str, t: str) -> int:
    return s.index(t)


def m_rindex(s: str, t: str) -> int:
    return s.rindex(t)


def m_count(s: str, t: str) -> int:
    return s.count(t)


def m_count_at(s: str, t: str, i: int) -> int:
    return s.count(t, i) + 100 * s.count(t, 0, i)


def m_find_loop(s: str, t: str) -> int:
    n = 0
    i = s.find(t)
    while i >= 0 and n < 50:
        n += 1
        i = s.find(t, i + 1)
    return n


def m_replace(s: str, t: str) -> str:
    return s.replace(t, 'Z') + '|' + s.replace('a', t)


def m_replace_some(s: str, t: str, n: int) -> str:
    return s.replace(t, '', n)


def m_prefix(s: str, t: str) -> str:
    return s.removeprefix(t) + '|' + s.removesuffix(t)


def m_pad(s: str, n: int) -> str:
    return s.ljust(n) + '|' + s.rjust(n) + '|' + s.center(n) + '|' + s.zfill(n)


def m_pad_with(s: str, n: int, t: str) -> str:
    return s.ljust(n, t) + s.rjust(n, '*') + s.center(n, '\u3042')


def m_tabs(s: str, n: int) -> str:
    return s.expandtabs() + s.expandtabs(n)


def m_split_count(s: str) -> int:
    n = 0
    for w in s.split():
        n += len(w)
    return n


def m_split_named(s: str) -> list[str]:
    return s.split('a', maxsplit=1) + s.rsplit(sep='a', maxsplit=1) + s.splitlines(keepends=True)


def m_named(s: str) -> bytes:
    return s.replace('a', 'bc', count=1).expandtabs(tabsize=4).encode(encoding='utf-8') + s.encode('ascii', 'replace')


def m_split_at(s: str, t: str) -> int:
    n = 0
    for w in s.split(t):
        n = n * 7 + len(w)
    return n


def m_split(s: str) -> list[str]:
    return s.split(',')


def m_split_some(s: str, t: str, n: int) -> list[str]:
    return s.split(t, n) if n > 1 else s.rsplit(t, n)


def m_split_none(s: str, n: int) -> list[str]:
    return s.split(None, n)


def m_fields(s: str) -> str:
    words = s.split()
    if len(words) > 1:
        return words[1] + words[0]
    return s


def m_lines(s: str) -> int:
    n = 0
    for line in s.splitlines():
        if line.strip():
            n += 1
    return n


def m_lines_ends(s: str, keep: bool) -> list[str]:
    return s.splitlines(keep)


def m_partition(s: str, t: str) -> str:
    head, sep, tail = s.partition(t)
    a, b, c = s.rpartition(t)
    return head + '1' + sep + '2' + tail + '3' + a + '4' + b + '5' + c


def m_join(xs: list[str], s: str) -> str:
    return s.join(xs)


def m_join_text(s: str, t: str) -> str:
    return t.join(s)


def m_join_split(s: str, t: str) -> str:
    return t.join(s.split())


def m_encode(s: str) -> int:
    return len(s.encode())


def m_acronym(s: str) -> str:
    r = ''
    for w in s.split():
        r += w[0].upper()
    return r


def m_parse(s: str) -> dict[str, str]:
    """key=value; key=value"""
    out: dict[str, str] = {}
    for part in s.split(';'):
        key, sep, value = part.partition('=')
        if sep:
            out[key.strip()] = value.strip()
    return out


def m_word_counts(s: str) -> dict[str, int]:
    counts: dict[str, int] = {}
    for w in s.lower().split():
        w = w.strip('.,!?')
        counts[w] = counts.get(w, 0) + 1
    return counts


def m_translate(s: str) -> str:
    return s.translate({97: 'A', 98: None, 99: 100})


def m_starts_any(s: str, t: str, i: int) -> int:
    return s.startswith((t, 'a')) + 2 * s.endswith((t, 'c', '')) + 4 * s.startswith(('a', 'he'), i) + 8 * s.endswith(('b', t), 0, i)


def m_starts_none(s: str, ts: tuple[str, ...]) -> bool:
    return s.startswith(ts) and s.endswith(ts)


def m_join_tuple(s: str, t: str) -> str:
    return t.join((s, t, s)) + '-'.join(())


def m_join_dict(d: dict[str, int], t: str) -> str:
    return t.join(d)


def m_join_set(xs: set[str]) -> str:
    return ''.join(xs)


def m_lines_int(s: str, n: int) -> list[str]:
    return s.splitlines(n)


def m_flags(s: str, b: bool) -> str:
    return s.zfill(b) + s.center(b) + s.replace('a', 'b', b) + s.expandtabs(b)

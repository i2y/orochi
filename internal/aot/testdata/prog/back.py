# Calls the entry's functions through the entry imported under its own
# name: a second module object of main.py, whose code binds to the same
# compiled functions.

import lzy
import main


def via_main(x: int) -> int:
    return main.twice(x) + 1

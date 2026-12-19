# One half of an import cycle: ping calls cyc_b's pong by a module
# attribute, and cyc_b calls ping by a from-import and by a module
# attribute. ping is defined before the import, so that cyc_b's from-import
# finds it while this module is still being imported.


def ping(n: int) -> int:
    if n <= 0:
        return 0
    return cyc_b.pong(n - 1) + 1


import cyc_b

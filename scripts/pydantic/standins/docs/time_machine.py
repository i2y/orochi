"""The function travel of the package time_machine, without moving the clock: examples that print the time fail with every Python."""

from contextlib import nullcontext


def travel(destination, *, tick=True):
    return nullcontext()

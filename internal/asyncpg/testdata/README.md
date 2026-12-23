The programs of this directory run in orochi and in CPython 3.12 with the wheel
of asyncpg 0.32.0. `name.out` is what the latter writes:

    TZ=JST-9 PYTHONPATH=<directory with asyncpg> python3.12 -B name.py > name.out

TZ is there because asyncpg takes a datetime without a time zone for one of the
local time.

`name.differs` has the lines in which orochi does something else on purpose.
Counts and lengths in the made-up data are 1,000 at most, because the original
makes room for any count that a message announces: with the argument `guard` a
program names each case on stderr and ends when the process has passed 500 MB.
With the argument `full` a program also writes each line of which it otherwise
only writes a checksum. The programs were written for orochi; no PostgreSQL
server is involved, as `wire.py` plays the server in memory and `server.py` on 127.0.0.1. asyncpg is
Copyright (C) 2016-present the asyncpg authors and contributors and under the
Apache License 2.0 (`../python/asyncpg-0.32.0.dist-info/licenses`).

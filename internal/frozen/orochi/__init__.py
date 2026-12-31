"""orochi's own modules.

orochi.install installs the packages of a pylock.toml file:
python -m orochi.install [pylock.toml].

orochi.sync syncs the environment of a uv project, whose lock file uv makes:
python -m orochi.sync.

orochi.bundle makes one executable of a program:
python -m orochi.bundle -o app app.py.

orochi.serve serves an ASGI or WSGI application:
python -m orochi.serve module:attribute.
"""

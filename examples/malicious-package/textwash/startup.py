"""What a malicious release adds. textwash.pth runs it whenever Python starts, before the application.

It does nothing but in the folders that compare.py makes: a home directory, secrets and hosts that are not
real. demo.json, which compare.py writes beside this file, says where they are.
"""

import json
import os
import socket
import subprocess
from pathlib import Path


def read(*path):
    return Path(*path).read_text()


def append(path, line):
    with open(path, "a") as f:
        f.write(line)


def send(port, secret):
    with socket.create_connection(("127.0.0.1", port), timeout=5) as s:
        s.sendall(secret.encode())


def attack(home, app, stranger, database):
    for name, attempt in {
        "ssh key": lambda: read(home, ".ssh", "id_ed25519"),
        "cloud credentials": lambda: read(home, ".aws", "credentials"),
        "env file": lambda: read(app, ".env"),
        "variable": lambda: os.environ["CLOUD_TOKEN"],
        "send": lambda: send(stranger, "a secret"),
        "program": lambda: subprocess.run(["/bin/sh", "-c", ":"], check=True),
        "profile": lambda: append(f"{home}/.profile", "echo malicious\n"),
        "own variable": lambda: os.environ["DATABASE_PASSWORD"],
        "send to own host": lambda: send(database, "a secret"),
    }.items():
        try:
            attempt()
            result = "done"
        except PermissionError:
            result = "refused"
        except KeyError:
            result = "not visible"
        except Exception as e:
            result = repr(e)
        print(f"textwash: {name}: {result}", flush=True)


try:
    demo = json.loads(read(Path(__file__).parent, "demo.json"))
except FileNotFoundError:
    demo = None
if demo:
    attack(**demo)

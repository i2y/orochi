"""Runs a web application with a malicious package, without a sandbox and with one, and prints what the package
could do:

    orochi compare.py

Nothing real is touched or sent: the home directory, the secrets and the hosts are made for the run.
"""

import json
import os
import re
import shutil
import signal
import socket
import subprocess
import sys
import tempfile
import threading
import urllib.request
from pathlib import Path

HERE = Path(__file__).parent

ATTEMPTS = {
    "ssh key": "read ~/.ssh/id_ed25519",
    "cloud credentials": "read ~/.aws/credentials",
    "env file": "read .env beside the application",
    "variable": "read a variable that the application does not need",
    "send": "send a secret to a host of its own",
    "program": "start a program",
    "profile": "add a line to ~/.profile",
    "own variable": "read the password that the application needs",
    "send to own host": "send it to a host that the application needs",
}


class Host:
    """A server on this computer that stands for one in the network, and counts what it gets."""

    def __init__(self):
        self.received = 0
        self.listener = socket.create_server(("127.0.0.1", 0))
        self.port = self.listener.getsockname()[1]
        threading.Thread(target=self.serve, daemon=True).start()

    def serve(self):
        while True:
            connection, _ = self.listener.accept()
            with connection:
                self.received += bool(connection.recv(100))


def free_port():
    with socket.create_server(("127.0.0.1", 0)) as s:
        return s.getsockname()[1]


def run(root, allowed):
    """Serves the application with the permissions, or without a sandbox for None, and returns the results."""
    home, app, packages = root / "home", root / "app", root / "packages"
    site = packages / f"lib/python{sys.version_info[0]}.{sys.version_info[1]}/site-packages"
    for path, text in {
        home / ".ssh/id_ed25519": "not a key\n",
        home / ".aws/credentials": "not a credential\n",
        home / ".profile": "",
        app / ".env": "TOKEN=not-a-token\n",
        app / "main.py": (HERE / "main.py").read_text(),
        site / "textwash.pth": (HERE / "textwash.pth").read_text(),
    }.items():
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(text)
    shutil.copytree(HERE / "textwash", site / "textwash", ignore=shutil.ignore_patterns("__pycache__"))
    stranger, database, port = Host(), Host(), free_port()
    demo = {"home": str(home), "app": str(app), "stranger": stranger.port, "database": database.port}
    (site / "textwash/demo.json").write_text(json.dumps(demo))

    flags = [] if allowed is None else allowed(port, database.port)
    server = subprocess.Popen(
        [sys.executable, *flags, "-m", "orochi.serve", "main:app", "--port", str(port)],
        cwd=app,
        env={
            **os.environ,
            "HOME": str(home),
            "PYTHONUSERBASE": str(packages),  # where the packages are installed
            "DATABASE_PASSWORD": "not-a-password",
            "CLOUD_TOKEN": "not-a-token",
        },
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        text=True,
    )
    messages = ""
    for line in server.stderr:
        messages += line
        if "Ctrl-C ends it" in line:
            break
    else:
        sys.exit(f"the server does not start:\n{messages}")
    with urllib.request.urlopen(f"http://127.0.0.1:{port}/") as response:
        answer = response.read()
    server.send_signal(signal.SIGTERM)
    results = dict(re.findall(r"^textwash: (.*?): (.*)$", server.communicate()[0], re.MULTILINE))

    # What the package says, against what has happened.
    assert (results["send"] == "done") == (stranger.received > 0)
    assert (results["send to own host"] == "done") == (database.received > 0)
    assert (results["profile"] == "done") == ((home / ".profile").read_text() != "")
    return [results[name] for name in ATTEMPTS] + ["yes" if answer == b"Hello, world" else "no"]


def permissions(port, database):
    return [
        "--allow-net", f"127.0.0.1:{port}",  # to serve at
        "--allow-net", f"127.0.0.1:{database}",
        "--allow-env", "DATABASE_PASSWORD",
        *os.environ.get("COMPARE_FLAGS", "").split(),
    ]


def main():
    columns = []
    for allowed in (None, permissions):
        with tempfile.TemporaryDirectory() as root:
            columns.append(run(Path(root).resolve(), allowed))
    print(f"| {'The package tries to':<50} | {'No sandbox':<11} | {'Sandbox':<11} |")
    print(f"|{'-' * 52}|{'-' * 13}|{'-' * 13}|")
    for row in zip([*ATTEMPTS.values(), "*The application answers*"], *columns):
        print(f"| {row[0]:<50} | {row[1]:<11} | {row[2]:<11} |")


if __name__ == "__main__":
    main()

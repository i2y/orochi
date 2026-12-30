"""Builds the wheels: one for each system, each with the orochi program inside.

    python3 build_wheel.py                          # for this system, into dist/
    python3 build_wheel.py linux/amd64 darwin/arm64 # for others: Go builds them all on one machine
    pip wheel .                                     # it is also the build backend of pyproject.toml

It needs Go and Python 3.11 or later, and nothing else.
"""
import base64
import hashlib
import os
import platform
import re
import subprocess
import sys
import tempfile
import tomllib
import zipfile

ROOT = os.path.dirname(os.path.abspath(__file__))
REPO = os.path.dirname(ROOT)
TAGS = {
    "darwin/arm64": "macosx_13_0_arm64",
    "darwin/amd64": "macosx_13_0_x86_64",
    "linux/arm64": "manylinux2014_aarch64.manylinux_2_17_aarch64.musllinux_1_1_aarch64",
    "linux/amd64": "manylinux2014_x86_64.manylinux_2_17_x86_64.musllinux_1_1_x86_64",
}


def here() -> str:
    machine = {"x86_64": "amd64", "aarch64": "arm64"}.get(platform.machine(), platform.machine())
    return f"{platform.system().lower()}/{machine}"


def read(path: str) -> bytes:
    with open(path, "rb") as f:
        return f.read()


def program(target: str) -> bytes:
    goos, goarch = target.split("/")
    with tempfile.TemporaryDirectory() as d:
        out = os.path.join(d, "orochi")
        env = dict(os.environ, GOOS=goos, GOARCH=goarch, CGO_ENABLED="0")
        subprocess.run(
            [os.environ.get("GO", "go"), "build", "-trimpath", "-ldflags=-s -w", f"-pgo={REPO}/cmd/orochi/default.pgo", "-o", out, "."],
            cwd=f"{ROOT}/runtime", env=env, check=True)
        return read(out)


def metadata(project: dict) -> bytes:
    lines = ["Metadata-Version: 2.4", f"Name: {project['name']}", f"Version: {project['version']}", f"Summary: {project['description']}",
             f"License-Expression: {project['license']}", "License-File: LICENSE", "License-File: THIRD_PARTY_NOTICES.md",
             f"Requires-Python: {project['requires-python']}", f"Keywords: {','.join(project['keywords'])}"]
    lines += [f"Classifier: {c}" for c in project["classifiers"]] + [f"Project-URL: {k}, {v}" for k, v in project["urls"].items()]
    lines += ["Description-Content-Type: text/markdown", "", read(f"{ROOT}/{project['readme']}").decode()]
    return "\n".join(lines).encode()


def wheel(target: str, folder: str) -> str:
    if target not in TAGS:
        sys.exit(f"orochi-sandbox has no wheel for {target}")
    with open(f"{ROOT}/pyproject.toml", "rb") as f:
        project = tomllib.load(f)["project"]
    orochi = re.search(r"i2y/orochi v([0-9.]+)", read(f"{ROOT}/runtime/go.mod").decode())[1]
    if re.sub(r"\.post\d+$", "", project["version"]) != orochi:
        sys.exit(f"the package is {project['version']}, but runtime/go.mod has orochi {orochi}")
    name = project["name"].replace("-", "_")
    info = f"{name}-{project['version']}.dist-info"
    source = f"{ROOT}/src/{name}"
    files = {f"{name}/{f}": read(f"{source}/{f}") for f in sorted(os.listdir(source)) if f.endswith((".py", ".typed"))}
    files[f"{name}/bin/orochi"] = program(target)
    for f in ("LICENSE", "THIRD_PARTY_NOTICES.md"):
        files[f"{info}/licenses/{f}"] = read(f"{REPO}/{f}")
    files[f"{info}/METADATA"] = metadata(project)
    tags = "".join(f"Tag: py3-none-{t}\n" for t in TAGS[target].split("."))
    files[f"{info}/WHEEL"] = f"Wheel-Version: 1.0\nGenerator: orochi build_wheel\nRoot-Is-Purelib: false\n{tags}".encode()
    files[f"{info}/entry_points.txt"] = ("[console_scripts]\n" + "".join(f"{k} = {v}\n" for k, v in project["scripts"].items())).encode()
    record = [f"{n},sha256={base64.urlsafe_b64encode(hashlib.sha256(b).digest()).rstrip(b'=').decode()},{len(b)}" for n, b in files.items()]
    files[f"{info}/RECORD"] = "\n".join([*record, f"{info}/RECORD,,", ""]).encode()
    out = f"{name}-{project['version']}-py3-none-{TAGS[target]}.whl"
    os.makedirs(folder, exist_ok=True)
    with zipfile.ZipFile(os.path.join(folder, out), "w", zipfile.ZIP_DEFLATED, compresslevel=9) as z:
        for n, b in files.items():
            i = zipfile.ZipInfo(n, (2020, 2, 2, 0, 0, 0))  # the same bytes each time
            i.compress_type = zipfile.ZIP_DEFLATED
            i.external_attr = (0o100755 if n.endswith("/bin/orochi") else 0o100644) << 16
            z.writestr(i, b)
    return out


def build_wheel(wheel_directory, config_settings=None, metadata_directory=None):
    return wheel(here(), wheel_directory)


if __name__ == "__main__":
    for t in sys.argv[1:] or [here()]:
        print(wheel(t, f"{ROOT}/dist"))

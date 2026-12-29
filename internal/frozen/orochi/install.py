"""Install the packages of a pylock.toml file (PEP 751).

    python -m orochi.install [options] [pylock.toml]

The lock file decides the packages: there is no resolver. The packages
install into the environment of the interpreter that runs this module, as
pip installs them, or into --target DIR. Wheels only, unless --allow-sdist:
a pure wheel (py3-none-any, or py3-none-<platform>) chosen in the order of
the tags of this interpreter; an sdist then goes to the environment's pip.
The sha256 of every archive is checked, and archives are kept in a cache
keyed by their hash.

The selection (markers, extras, dependency groups, tags) is packaging's
(orochi._packaging, packaging 26.2, as pip 26.1.2 vendors it); the work is
done by the built-in module _orochi_install, in Go.
"""

import os
import sys

_PROG = "orochi.install"


class _Error(Exception):
    pass


def _parse_args(argv):
    import argparse

    parser = argparse.ArgumentParser(
        prog=f"{os.path.basename(sys.executable) or 'python'} -m orochi.install",
        description="Install the packages of a pylock.toml file (PEP 751) "
        "into this environment.",
    )
    parser.add_argument(
        "lockfile", nargs="?", default="pylock.toml",
        help="the lock file (default: pylock.toml)",
    )
    parser.add_argument(
        "--target", metavar="DIR",
        help="install into DIR instead of the environment",
    )
    parser.add_argument(
        "--extras", action="append", default=[], metavar="EXTRA[,EXTRA...]",
        help="extras of the lock to install (repeatable)",
    )
    groups = parser.add_mutually_exclusive_group()
    groups.add_argument(
        "--group", action="append", default=[], metavar="GROUP[,GROUP...]",
        help="dependency groups to install besides the default groups "
        "(repeatable)",
    )
    groups.add_argument(
        "--only-group", action="append", default=[], metavar="GROUP[,GROUP...]",
        help="install these dependency groups instead of the default groups "
        "(repeatable)",
    )
    parser.add_argument(
        "--no-compile", action="store_true",
        help="do not compile the Python files to bytecode",
    )
    parser.add_argument(
        "--offline", action="store_true",
        help="use only the archives of the cache",
    )
    parser.add_argument(
        "--cache-dir", metavar="DIR",
        help="the cache of archives (default: the user cache directory "
        "of orochi)",
    )
    parser.add_argument(
        "--no-cache", action="store_true",
        help="neither read nor fill the cache",
    )
    parser.add_argument(
        "--allow-sdist", action="store_true",
        help="build a package that has no usable wheel from its sdist, "
        "with the environment's pip",
    )
    parser.add_argument(
        "--dry-run", action="store_true",
        help="print what would be installed, and change nothing",
    )
    parser.add_argument(
        "-q", "--quiet", action="store_true",
        help="print nothing but errors",
    )
    parser.add_argument(
        "-v", "--verbose", action="store_true",
        help="print a line for each package",
    )
    args = parser.parse_args(argv)
    if args.offline and args.no_cache:
        parser.error("--offline needs the cache: it cannot go with --no-cache")
    # orochi.sync, which installs with this module, sets its own.
    args.prog = _PROG
    args.pip_env = None
    args.needs_cffi = None  # a pylock.toml does not say what needs a package
    return args


def _split(values):
    out = []
    for value in values:
        out.extend(v.strip() for v in value.split(",") if v.strip())
    return out


def _running_under_virtualenv():
    return sys.prefix != getattr(sys, "base_prefix", sys.prefix) or hasattr(
        sys, "real_prefix"
    )


def _scheme(target):
    """The directories of the installation, as pip's get_scheme()."""
    import sysconfig

    python_xy = f"python{sys.version_info[0]}.{sys.version_info[1]}"
    if target is not None:
        # pip --target installs with the home scheme into a temporary
        # directory, then moves the library directory's contents and the
        # other directories into the target: that layout is made directly.
        home = os.path.abspath(target)
        keys = ["installed_base", "base", "installed_platbase", "platbase",
                "prefix", "exec_prefix"]
        if sysconfig.get_config_var("userbase") is not None:
            keys.append("userbase")
        paths = sysconfig.get_paths(
            scheme=sysconfig.get_preferred_scheme("home"),
            vars={k: home for k in keys},
        )
        if _running_under_virtualenv():
            paths["include"] = os.path.join(home, "include", "site", python_xy)
        return {
            "purelib": home,
            "platlib": home,
            "scripts": paths["scripts"],
            "data": paths["data"],
            "headers": paths["include"],
        }, home
    paths = sysconfig.get_paths(scheme=sysconfig.get_preferred_scheme("prefix"))
    if _running_under_virtualenv():
        paths["include"] = os.path.join(sys.prefix, "include", "site", python_xy)
        prefix = os.path.realpath(sys.prefix)
    else:
        prefix = ""
        marker = os.path.join(sysconfig.get_path("stdlib"), "EXTERNALLY-MANAGED")
        if os.path.isfile(marker):
            raise _Error(
                "this environment is externally managed (PEP 668): make a "
                "virtual environment (orochi -m venv .venv) or use --target"
            )
    return {
        "purelib": paths["purelib"],
        "platlib": paths["platlib"],
        "scripts": paths["scripts"],
        "data": paths["data"],
        "headers": paths["include"],
    }, prefix


def _file_name(dist):
    name = getattr(dist, "name", None)
    if name:
        return name
    location = dist.path if dist.path is not None else dist.url
    return location.replace("\\", "/").rstrip("/").rpartition("/")[2].split("?")[0].split("#")[0]


def _built_in():
    """The packages that are part of the executable: {canonical name: version}."""
    from importlib import metadata
    from orochi._packaging.utils import canonicalize_name

    if not hasattr(os, "__file__"):
        # The standard library has no directory in which they are found, when a
        # Go program gives the interpreter its own (orochi.Options.Path).
        return {}
    stdlib = os.path.dirname(os.__file__)
    return {canonicalize_name(d.name): d.version
            for d in metadata.distributions(path=[stdlib])}


# The packages of _built_in() that take the place of any version of a lock file:
# what needs them asks for no exact version. Pydantic does, and checks it.
_ANY_VERSION = frozenset(["greenlet", "rpds-py"])


def _with_built_in(lock, built_in):
    """The lock with a wheel for every interpreter in place of the files of
    the packages in built_in: select() then applies their markers and groups,
    and does not look for a wheel that fits."""
    from dataclasses import replace
    from orochi._packaging import pylock
    from orochi._packaging.utils import canonicalize_name

    packages = []
    for package in lock.packages:
        if (canonicalize_name(package.name) in built_in
                and (package.wheels or package.sdist or package.archive)):
            name = f"{package.name.replace('-', '_')}-{package.version or 0}-py3-none-any.whl"
            package = replace(package, archive=None, sdist=None, wheels=[
                pylock.PackageWheel(name=name, url=name, hashes={"sha256": ""})])
        packages.append(package)
    return replace(lock, packages=packages)


def _without_cffi(lock, built_in, args, select):
    """What select(lock) returns, without cffi, or None when it has to stay.
    The original of cryptography needs cffi, which cannot run on orochi, and
    the built-in one does not. Where another package needs it too, or where
    nobody knows, it is an error as any package that does not run."""
    from dataclasses import replace
    from orochi._packaging.utils import canonicalize_name

    cffi = [p for p in lock.packages if canonicalize_name(p.name) == "cffi"]
    if not cffi or args.needs_cffi is None or "cryptography" not in built_in:
        return None
    needs = args.needs_cffi()
    if needs is None:
        return None
    selected = select(replace(lock, packages=[
        p for p in lock.packages if canonicalize_name(p.name) != "cffi"]))
    if needs & {canonicalize_name(p.name) for p, _ in selected} != {"cryptography"}:
        return None
    if not args.quiet:
        print(f"{args.prog}: left out cffi {cffi[0].version or ''}: only "
              f"cryptography needs it, and the one of orochi does not",
              file=sys.stderr)
    return selected


def _plan(lock, lock_path, args, tags):
    """The packages to install: one dict for each, in the lock's order."""
    from orochi._packaging import pylock
    from orochi._packaging.utils import (
        canonicalize_name, parse_sdist_filename, parse_wheel_filename,
    )

    extras = _split(args.extras)
    known = {canonicalize_name(e) for e in (lock.extras or [])}
    for extra in extras:
        if canonicalize_name(extra) not in known:
            raise _Error(f"the lock file has no extra {extra!r}")
    if args.group or args.only_group:
        wanted = _split(args.only_group or args.group)
        known = {canonicalize_name(g) for g in
                 list(lock.dependency_groups or []) + list(lock.default_groups or [])}
        for group in wanted:
            if canonicalize_name(group) not in known:
                raise _Error(f"the lock file has no dependency group {group!r}")
        if args.only_group:
            groups = wanted
        else:
            groups = list(lock.default_groups or []) + wanted
    else:
        groups = None  # the default groups
    built_in = _built_in()
    lock = _with_built_in(lock, built_in)

    def select(lock):
        try:
            return list(lock.select(tags=tags, extras=extras,
                                    dependency_groups=groups))
        except pylock.PylockSelectError as e:
            raise _Error(str(e)) from None

    selected = _without_cffi(lock, built_in, args, select) or select(lock)

    lock_dir = os.path.dirname(os.path.abspath(lock_path))
    plan = []
    for package, dist in selected:
        if isinstance(dist, (pylock.PackageVcs, pylock.PackageDirectory)):
            kind = "vcs" if isinstance(dist, pylock.PackageVcs) else "directory"
            if args.prog != _PROG:
                where = getattr(dist, "url", None) or getattr(dist, "path", None)
                raise _Error(
                    f"{package.name}: the lock file has it from "
                    f"{_redact(where) if kind == 'vcs' else where} ({kind}): "
                    f"{args.prog} installs no members of a workspace, local "
                    f"directories or repositories"
                )
            raise _Error(
                f"{package.name}: orochi.install does not install {kind} "
                f"sources; install it with pip"
            )
        name = canonicalize_name(package.name)
        there = built_in.get(name)
        if there is not None:
            p = {"name": package.name, "version": there, "kind": "built-in"}
            if package.version and not _same_version(there, str(package.version)):
                if name not in _ANY_VERSION:
                    pin = f"{package.name}=={there}"
                    if args.prog != _PROG:
                        pin += (f', with this line in the table [tool.uv] of '
                                f'pyproject.toml: constraint-dependencies = ["{pin}"]')
                    raise _Error(
                        f"the lock file has {package.name} {package.version}, but "
                        f"{package.name} {there} is a part of orochi and no other "
                        f"version runs on it: lock {pin}"
                    )
                p["locked"] = str(package.version)
            plan.append(p)
            continue
        filename = _file_name(dist)
        direct_url = ""
        if isinstance(dist, pylock.PackageArchive):
            if dist.subdirectory:
                raise _Error(f"{package.name}: archives with a subdirectory "
                             f"are not supported; install it with pip")
            kind = "wheel" if filename.endswith(".whl") else "sdist"
        elif isinstance(dist, pylock.PackageWheel):
            kind = "wheel"
        else:
            kind = "sdist"
        version = package.version
        if kind == "wheel":
            try:
                _, wheel_version, _, wheel_tags = parse_wheel_filename(filename)
            except Exception as e:
                raise _Error(f"{package.name}: invalid wheel file name "
                             f"{filename!r}: {e}") from None
            if isinstance(dist, pylock.PackageArchive) and not (wheel_tags & set(tags)):
                raise _Error(f"{package.name}: {filename} is not a supported "
                             f"wheel for this interpreter")
            if version is None:
                version = wheel_version
        elif version is None and kind == "sdist":
            try:
                version = parse_sdist_filename(filename)[1]
            except Exception:
                version = None
        sha256 = dist.hashes.get("sha256")
        if not sha256:
            raise _Error(f"{package.name}: the lock file gives no sha256 "
                         f"for {filename}")
        path = url = None
        if dist.path is not None:
            path = dist.path
            if not os.path.isabs(path):
                path = os.path.join(lock_dir, path)
                if ".." in dist.path.replace("\\", "/").split("/"):
                    path = os.path.realpath(path)
        else:
            url = dist.url
        if isinstance(dist, pylock.PackageArchive) and kind == "wheel":
            import json
            # pip's DirectUrl.to_json() of the archive's URL and hash.
            from urllib.request import pathname2url
            location = url if url is not None else pathname2url(path, add_scheme=True)
            direct_url = json.dumps({
                "archive_info": {"hash": f"sha256={sha256}",
                                 "hashes": {"sha256": sha256}},
                "url": location,
            }, sort_keys=True)
        plan.append({
            "name": package.name,
            "version": str(version) if version is not None else "",
            "kind": kind,
            "filename": filename,
            "url": url or "",
            "path": path or "",
            "size": dist.size,
            "sha256": sha256,
            "direct_url": direct_url,
            "requested": True,
            "archive": isinstance(dist, pylock.PackageArchive),
        })
    return plan


def _same_version(a, b):
    from orochi._packaging.version import InvalidVersion, Version

    try:
        return Version(a) == Version(b)
    except InvalidVersion:
        return a == b


def _human(n):
    for unit in ("B", "kB", "MB", "GB"):
        if n < 1000 or unit == "GB":
            return f"{n:.0f} {unit}" if unit == "B" else f"{n:.1f} {unit}"
        n /= 1000


def _sdist_lock(item):
    """A lock file of the package of item alone, whose sdist is the file
    item["filename"] next to it, with the lock's sha256. pip installs a
    package of a lock file as `name==version` pinned to the lock's link
    (install_req_from_pylock_package), so it records what it records for
    the same package of the whole lock file: no direct_url.json, REQUESTED.
    Given the file itself (pip install FILE), pip would record the file's
    temporary URL in direct_url.json instead."""
    import json

    q = json.dumps  # a JSON string is a TOML basic string
    lines = [
        'lock-version = "1.0"',
        f"created-by = {q(_PROG)}",
        "",
        "[[packages]]",
        f"name = {q(item['name'])}",
    ]
    if item["version"]:
        lines.append(f"version = {q(item['version'])}")
    lines.append(f"sdist = {{ path = {q(item['filename'])}, "
                 f"hashes = {{ sha256 = {q(item['sha256'])} }} }}")
    return "\n".join(lines) + "\n"


def _pip_command(lock, args):
    """The command that builds and installs the sdist of the lock file lock
    (_sdist_lock) with the environment's pip: pip uses the file that
    orochi.install checked, next to the lock, and does not fetch it again;
    it fetches only the build dependencies (the build backend), from its
    index, as for any sdist."""
    cmd = [sys.executable, "-m", "pip", "install", "--no-deps",
           "--disable-pip-version-check", "--no-input"]
    if args.target is not None:
        cmd += ["--target", os.path.abspath(args.target), "--upgrade"]
    if args.no_compile:
        cmd.append("--no-compile")
    if args.offline:
        cmd.append("--no-index")
    if args.no_cache:
        cmd.append("--no-cache-dir")
    if not args.verbose:
        cmd.append("-q")
    return cmd + ["-r", lock]


def _build_sdists(sdists, args, out):
    import subprocess
    import tempfile

    for item in sdists:
        name = item["filename"]
        if name in ("", ".", "..") or "/" in name or os.sep in name:
            raise _Error(f"{item['name']}: invalid sdist file name {name!r}")
        with tempfile.TemporaryDirectory(prefix="orochi-install-") as tmp:
            local = os.path.join(tmp, name)
            try:
                os.link(item["file"], local)
            except OSError:
                import shutil
                shutil.copyfile(item["file"], local)
            lock = os.path.join(tmp, "pylock.toml")
            with open(lock, "w", encoding="utf-8") as f:
                f.write(_sdist_lock(item))
            cmd = _pip_command(lock, args)
            if args.verbose:
                import shlex
                print("  " + shlex.join(cmd), flush=True)
            env = args.pip_env() if args.pip_env is not None else None
            if subprocess.run(cmd, env=env).returncode != 0:
                raise _Error(f"{item['name']}: pip failed to build and "
                             f"install {item['filename']}")
        out.append(item)


_USER_AGENT = "orochi.install"
_CHUNK = 1 << 16
_TIMEOUT = 15  # seconds, pip's default --timeout


def _redact(url):
    # pip's redact_auth_from_url.
    from urllib.parse import urlsplit, urlunsplit

    parts = urlsplit(url)
    if parts.username is None and parts.password is None:
        return url
    host = parts.hostname or ""
    if parts.port is not None:
        host += f":{parts.port}"
    user = "****" if parts.password is None else f"{parts.username}:****"
    return urlunsplit(parts._replace(netloc=f"{user}@{host}"))


def _request(url):
    """The urllib request of url: the user and password of the URL, which
    urllib does not send, go into an Authorization header, as requests
    sends them for pip."""
    import base64
    import urllib.request
    from urllib.parse import unquote, urlsplit, urlunsplit

    headers = {"User-Agent": _USER_AGENT}
    parts = urlsplit(url)
    if parts.username is not None or parts.password is not None:
        cred = f"{unquote(parts.username or '')}:{unquote(parts.password or '')}"
        headers["Authorization"] = "Basic " + base64.b64encode(cred.encode()).decode()
        url = urlunsplit(parts._replace(netloc=parts.netloc.rpartition("@")[2]))
    return urllib.request.Request(url, headers=headers)


class _Cancelled(Exception):
    pass


def _socket_of(resp):
    """The socket that resp reads from, or None."""
    raw = getattr(getattr(resp, "fp", None), "raw", None)
    return getattr(raw, "_sock", None)


def _download(p, directory, cancel, made, live):
    """Downloads the archive of p into a new temporary file of directory,
    with a few retries of the failures that a retry may cure, as pip
    retries. urlopen uses the default SSL context and the proxies of the
    environment. The file's hash and size are checked by
    _orochi_install.run, which moves it into the cache."""
    import http.client
    import tempfile
    import time
    import urllib.error
    import urllib.request

    fd, tmp = tempfile.mkstemp(prefix=".download-", dir=directory)
    made.append(tmp)
    url = p["url"]
    last = None
    with open(fd, "wb") as f:
        for attempt in range(3):
            if attempt:
                if cancel.wait(0.5 * attempt):
                    raise _Cancelled
                f.seek(0)
                f.truncate()
            try:
                with urllib.request.urlopen(_request(url), timeout=_TIMEOUT) as resp:
                    sock = _socket_of(resp)
                    if sock is not None:
                        live.add(sock)
                    try:
                        if cancel.is_set():
                            raise _Cancelled
                        while chunk := resp.read(_CHUNK):
                            if cancel.is_set():
                                raise _Cancelled
                            f.write(chunk)
                    finally:
                        live.discard(sock)
                return tmp
            except urllib.error.HTTPError as e:
                last = f"HTTP {e.code} {e.reason}"
                if e.code < 500 and e.code != 429:
                    break
            except (urllib.error.URLError, http.client.HTTPException, OSError) as e:
                reason = getattr(e, "reason", None) or e
                last = str(reason)
            if cancel.is_set():
                raise _Cancelled
    raise _Error(f"{p['name']}: downloading {_redact(url)}: {last}")


def _download_all(todo, dirs, jobs):
    """Downloads the archives of todo whose dirs entry names a directory, in
    a pool of threads, and records each file as the package's "download".
    On an error or a KeyboardInterrupt the other downloads stop and every
    file made is removed, so that the cache keeps no partial file."""
    import concurrent.futures
    import threading

    work = [(p, d) for p, d in zip(todo, dirs) if d]
    if not work:
        return
    cancel = threading.Event()
    made = []
    live = set()
    pool = concurrent.futures.ThreadPoolExecutor(
        max_workers=min(jobs, len(work)), thread_name_prefix="orochi.install")
    # The main thread waits for the downloads by reading a pipe, to which each
    # download writes a byte when it is done, and not with as_completed: a
    # KeyboardInterrupt can come between any two instructions, and one that
    # comes in the finally clause of threading.Condition.wait (which
    # as_completed calls) leaves the condition's lock released, so that the
    # clean-up fails with "RuntimeError: release unlocked lock". A
    # KeyboardInterrupt in os.read or in this loop leaves nothing half done.
    done_r, done_w = os.pipe()
    ok = False
    try:
        futures = {}
        for p, d in work:
            fut = pool.submit(_download, p, d, cancel, made, live)
            futures[fut] = p
            fut.add_done_callback(lambda _: os.write(done_w, b"."))
        # A future is done before its callback writes its byte, so each byte
        # read means that at least one more future is done.
        pending = set(futures)
        while pending:
            os.read(done_r, len(pending))
            for fut in [f for f in pending if f.done()]:
                pending.discard(fut)
                futures[fut]["download"] = fut.result()
        ok = True
    finally:
        if not ok:
            cancel.set()
            # A thread that waits for data wakes up when its socket is shut
            # down; the others see cancel between two reads.
            import socket
            for sock in list(live):
                try:
                    socket.socket.shutdown(sock, socket.SHUT_RDWR)
                except OSError:
                    pass
        pool.shutdown(wait=True, cancel_futures=True)
        # The callbacks have run: those of the threads before they ended,
        # those of the cancelled futures in shutdown.
        os.close(done_r)
        os.close(done_w)
        if not ok:
            for f in made:
                try:
                    os.remove(f)
                except OSError:
                    pass


def main(argv=None):
    import time

    start = time.perf_counter()
    args = _parse_args(argv)
    try:
        _main(args, start)
        return 0
    except _Error as e:
        print(f"{_PROG}: error: {e}", file=sys.stderr)
        return 1
    except KeyboardInterrupt:
        print(f"{_PROG}: interrupted", file=sys.stderr)
        return 130


def _main(args, start):
    """Installs the packages of args.lockfile, and returns the names of all
    that it has for this environment and the number of those installed."""
    import json
    import time
    import tomllib

    import _orochi_install
    from orochi._packaging import pylock
    from orochi._packaging.tags import sys_tags

    try:
        with open(args.lockfile, "rb") as f:
            data = tomllib.load(f)
    except OSError as e:
        raise _Error(f"cannot read {args.lockfile}: {e.strerror or e}") from None
    except tomllib.TOMLDecodeError as e:
        raise _Error(f"{args.lockfile} is not valid TOML: {e}") from None
    try:
        lock = pylock.Pylock.from_dict(data)
    except pylock.PylockValidationError as e:
        raise _Error(f"{args.lockfile} is not a valid lock file: {e}") from None

    if not sys.executable:
        raise _Error("sys.executable is empty: the interpreter's path is unknown")
    scheme, prefix = _scheme(args.target)
    tags = list(sys_tags())
    plan = _plan(lock, args.lockfile, args, tags)

    found = json.loads(_orochi_install.find_installed(json.dumps({
        "dirs": [scheme["purelib"], scheme["platlib"]],
        "names": [p["name"] for p in plan],
    })))
    if "error" in found:
        raise _Error(found["error"])
    found = found["found"]
    names = [p["name"] for p in plan]
    todo, kept = [], [p for p in plan if p["kind"] == "built-in"]
    plan = [p for p in plan if p["kind"] != "built-in"]
    if not args.quiet:
        for p in kept:
            if "locked" in p:
                print(f"{args.prog}: the lock file has {p['name']} {p['locked']}; "
                      f"{p['name']} {p['version']}, which is a part of orochi, "
                      f"takes its place", file=sys.stderr)
    from orochi._packaging.utils import canonicalize_name
    for p in plan:
        old = found.get(canonicalize_name(p["name"]))
        if old is not None and p["version"] and _same_version(old["version"], p["version"]):
            kept.append(p)
            continue
        p["replace"] = old if p["kind"] == "wheel" else None
        p["old_version"] = old["version"] if old is not None else None
        todo.append(p)

    # A package that only an sdist provides is an error without
    # --allow-sdist, unless the locked version is installed already.
    missing = [p for p in todo if p["kind"] == "sdist"]
    if missing and not args.allow_sdist:
        raise _Error(
            "no wheel of the lock file installs on this interpreter for: "
            + ", ".join(f"{p['name']} {p['version']}".rstrip() for p in missing)
            + ". orochi runs pure-Python wheels only; --allow-sdist builds "
            "these from their sdists with pip"
        )

    if args.dry_run:
        if not args.quiet:
            for p in kept:
                print(f"  = {p['name']} {p['version']} (already installed)")
            for p in todo:
                how = (f"{p['filename']}" if p["kind"] == "wheel"
                       else f"pip builds it from {p['filename']}")
                if p["old_version"] is not None:
                    print(f"  ~ {p['name']} {p['old_version']} -> {p['version']} ({how})")
                else:
                    print(f"  + {p['name']} {p['version']} ({how})")
            print(f"Would install {len(todo)} packages; "
                  f"{len(kept)} already installed")
        return names, len(todo)

    sdists = [p for p in todo if p["kind"] == "sdist"]
    if sdists and args.pip_env is None:
        import importlib.util
        if importlib.util.find_spec("pip") is None:
            raise _Error(
                "building " + ", ".join(p["name"] for p in sdists)
                + " from sdists needs pip, which this environment does not "
                "have (python -m ensurepip installs it)"
            )

    import tempfile
    import warnings

    environ = os.environ
    umask = os.umask(0)
    os.umask(umask)
    request = {
        "scheme": scheme,
        "prefix": prefix,
        "executable": sys.executable,
        "umask": umask,
        "cache_dir": "" if args.no_cache else os.path.abspath(args.cache_dir) if args.cache_dir else "",
        "no_cache": args.no_cache,
        "tmp_dir": tempfile.gettempdir(),
        "offline": args.offline,
        "jobs": 0,
        "compile": not args.no_compile,
        "cache_tag": sys.implementation.cache_tag,
        "optimization_tag": str(sys.flags.optimize) if sys.flags.optimize else "",
        "pycache_prefix": sys.pycache_prefix or "",
        "checked_hash_pycs": bool(environ.get("SOURCE_DATE_EPOCH")),
        "py_major": str(sys.version_info[0]),
        "py_major_minor": f"{sys.version_info[0]}.{sys.version_info[1]}",
        "ensurepip_options": environ.get("ENSUREPIP_OPTIONS", ""),
        "ensurepip_options_set": "ENSUREPIP_OPTIONS" in environ,
        "packages": todo,
        "fail_package": environ.get("_OROCHI_INSTALL_FAIL_PACKAGE", ""),
        "fail_after": int(environ.get("_OROCHI_INSTALL_FAIL_AFTER", "-1")),
    }
    if not todo:
        if not args.quiet and args.prog == _PROG:
            print(f"Nothing to install: {len(kept)} packages are already installed")
        return names, 0
    tmp_downloads = None
    try:
        if not args.offline:
            if args.no_cache:
                tmp_downloads = tempfile.mkdtemp(prefix="orochi-downloads-")
            plan = json.loads(_orochi_install.plan_downloads(
                json.dumps(dict(request, tmp_downloads=tmp_downloads or ""))))
            if plan.get("error"):
                raise _Error(plan["error"])
            _download_all(todo, plan["dirs"], 8)
        with warnings.catch_warnings():
            # pip compiles with the warnings ignored.
            warnings.simplefilter("ignore")
            result = json.loads(_orochi_install.run(json.dumps(request)))
    finally:
        if tmp_downloads is not None:
            import shutil
            shutil.rmtree(tmp_downloads, ignore_errors=True)
    done = result.get("packages") or []
    for r in done:
        for w in r.get("warnings") or []:
            if not args.quiet:
                print(f"{args.prog}: warning: {r['name']}: {w}", file=sys.stderr)
    if result.get("error"):
        installed = [r for r in done if r.get("status") == "installed"]
        if installed:
            print(f"{args.prog}: installed before the error: "
                  + ", ".join(f"{r['name']} {r['version']}" for r in installed),
                  file=sys.stderr)
        raise _Error(result["error"])

    by_name = {p["name"]: p for p in todo}
    built = []
    to_build = []
    for r in done:
        if r["status"] == "fetched":
            p = by_name[r["name"]]
            to_build.append(dict(p, file=r["file"]))
    try:
        if to_build:
            _build_sdists(to_build, args, built)
    finally:
        if result.get("sdist_dir"):
            import shutil
            shutil.rmtree(result["sdist_dir"], ignore_errors=True)

    elapsed = time.perf_counter() - start
    if not args.quiet:
        if args.verbose:
            for p in kept:
                print(f"  = {p['name']} {p['version']} (already installed)")
            for r in done:
                p = by_name[r["name"]]
                if r["status"] == "fetched":
                    how = f"built by pip from {p['filename']}"
                elif r.get("cached"):
                    how = "from the cache"
                elif r.get("downloaded"):
                    how = f"downloaded, {_human(r['downloaded'])}"
                else:
                    how = "from " + p["path"]
                if p["old_version"] is not None:
                    print(f"  ~ {p['name']} {p['old_version']} -> {p['version']} ({how})")
                else:
                    print(f"  + {p['name']} {p['version']} ({how})")
        n = len(done)
        line = f"Installed {n} package{'s' if n != 1 else ''} in {elapsed:.2f}s"
        if kept:
            line += f"; {len(kept)} already installed"
        print(line)
    return names, len(todo)


if __name__ == "__main__":
    sys.exit(main())

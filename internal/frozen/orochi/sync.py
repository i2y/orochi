"""Sync the environment of a uv project.

    python -m orochi.sync [options]

uv resolves and locks: it writes uv.lock, and exports it as a pylock.toml
file. orochi.install's code installs the packages of that file into the
project's environment (UV_PROJECT_ENVIRONMENT, or .venv in the project),
which uv makes when there is none. Then the project itself is installed, by
pip, and the packages that the lock file does not have are removed.

uv locks with a CPython that it finds, because it checks an existing uv.lock
only with an interpreter that it knows. Without one it locks with orochi,
and resolves again each time.
"""

import os
import sys

from orochi import install as _install

_PROG = "orochi.sync"
_Error = _install._Error

# Never removed, although the lock file does not have them.
_KEEP = ("pip", "setuptools", "wheel")

# The file of the project's .dist-info directory that says of which state of
# the project it is.
_STATE = "orochi_sync.json"


def _parse_args(argv):
    import argparse

    parser = argparse.ArgumentParser(
        prog=f"{os.path.basename(sys.executable or '') or 'python'} -m orochi.sync",
        description="Sync the environment of a uv project: uv locks, "
        "orochi installs.",
    )
    parser.add_argument(
        "--project", metavar="DIR",
        help="the project, or a directory in it (default: the current directory)",
    )
    lock = parser.add_mutually_exclusive_group()
    lock.add_argument(
        "--locked", action="store_true",
        help="fail when uv.lock is not up to date",
    )
    lock.add_argument(
        "--frozen", action="store_true",
        help="use uv.lock as it is, without a look whether it is up to date",
    )
    for option, text in (
        ("--extra", "install this extra of the project (repeatable)"),
        ("--group", "install this dependency group too (repeatable)"),
        ("--no-group", "leave out this dependency group (repeatable)"),
        ("--only-group", "install this dependency group alone, without the "
                         "project and its dependencies (repeatable)"),
    ):
        parser.add_argument(option, action="append", default=[],
                            metavar="NAME", help=text)
    parser.add_argument(
        "--all-extras", action="store_true", help="install all extras",
    )
    parser.add_argument(
        "--all-groups", action="store_true", help="install all dependency groups",
    )
    parser.add_argument(
        "--no-dev", action="store_true", help="leave out the group dev",
    )
    parser.add_argument(
        "--inexact", action="store_true",
        help="do not remove the packages that the lock file does not have",
    )
    parser.add_argument(
        "--no-install-project", action="store_true",
        help="do not install the project itself",
    )
    parser.add_argument(
        "--no-editable", action="store_true",
        help="install a copy of the project, not a link to its sources",
    )
    parser.add_argument(
        "--allow-sdist", action="store_true",
        help="build a package that has no usable wheel from its sdist, with pip",
    )
    parser.add_argument(
        "--offline", action="store_true",
        help="use only the caches of uv and of orochi.install",
    )
    parser.add_argument(
        "--dry-run", action="store_true",
        help="print what would be done, and change nothing",
    )
    parser.add_argument(
        "-q", "--quiet", action="store_true", help="print nothing but errors",
    )
    parser.add_argument(
        "-v", "--verbose", action="store_true",
        help="print a line for each package, and the commands",
    )
    args = parser.parse_args(argv)
    if os.environ.get("UV_OFFLINE", "").lower() in ("1", "true", "yes", "on"):
        args.offline = True
    return args


def _read_toml(path):
    import tomllib

    try:
        with open(path, "rb") as f:
            return tomllib.load(f)
    except OSError as e:
        raise _Error(f"cannot read {path}: {e.strerror or e}") from None
    except (tomllib.TOMLDecodeError, UnicodeDecodeError) as e:
        raise _Error(f"{path} is not valid TOML: {e}") from None


def _table(data, *names):
    """The table data[names[0]][names[1]]..., empty when there is none."""
    for name in names:
        data = data.get(name) if isinstance(data, dict) else None
    return data if isinstance(data, dict) else {}


def _find_project(start):
    """The directory of the pyproject.toml in start or above it."""
    start = os.path.realpath(start or os.curdir)
    if not os.path.isdir(start):
        raise _Error(f"{start} is not a directory")
    directory = start
    while not os.path.isfile(os.path.join(directory, "pyproject.toml")):
        parent = os.path.dirname(directory)
        if parent == directory:
            raise _Error(f"no pyproject.toml in {start} or above it "
                         f"(--project names the project)")
        directory = parent
    return directory


def _check_workspace(project):
    """Raises an error for a member of a workspace, whose lock file and
    environment are those of the workspace's root."""
    from pathlib import Path

    here = Path(project)
    for root in here.parents:
        if not (root / "pyproject.toml").is_file():
            continue
        try:
            data = _read_toml(root / "pyproject.toml")
        except _Error:
            continue
        workspace = _table(data, "tool", "uv", "workspace")
        if not workspace:
            continue
        name = here.relative_to(root)
        def named(key):
            return any(name.full_match(p) for p in workspace.get(key) or ())
        if named("members") and not named("exclude"):
            raise _Error(f"{project} is a member of the uv workspace {root}: "
                         f"{_PROG} does not sync members of a workspace")
        return


def _find_uv():
    import shutil

    name = os.environ.get("UV")
    uv = shutil.which(name or "uv")
    if uv is None:
        if name:
            raise _Error(f"the environment variable UV names {name}, "
                         f"which is not a program")
        raise _Error("uv is not on PATH, and it makes the lock file: install it "
                     "(https://docs.astral.sh/uv/), or name it with the "
                     "environment variable UV")
    return uv


def _run_uv(uv, command, args, options, **kwargs):
    """Runs uv, which prints its own messages. It never downloads a Python."""
    import subprocess

    cmd = [uv, command]
    if args.quiet:
        cmd.append("-q")
    if args.offline:
        cmd.append("--offline")
    cmd += options
    _show(cmd, args)
    try:
        return subprocess.run(
            cmd, env=dict(os.environ, UV_PYTHON_DOWNLOADS="never"), **kwargs,
        ).returncode
    except OSError as e:
        raise _Error(f"cannot run {uv}: {e.strerror or e}") from None


def _show(cmd, args):
    if args.verbose and not args.quiet:
        import shlex
        print("  " + shlex.join(cmd), flush=True)


def _find_cpython(uv, args, requires_python):
    """The path of a CPython for the project that uv finds, or None."""
    import subprocess

    # Without requires-python uv writes the minor version of its interpreter
    # into uv.lock as the lowest one: one above orochi's would not do.
    if not isinstance(requires_python, str) or not requires_python.strip():
        requires_python = f"<{sys.version_info[0]}.{sys.version_info[1] + 1}"
    cmd = [uv, "python", "find", "cpython" + "".join(requires_python.split())]
    _show(cmd, args)
    try:
        found = subprocess.run(
            cmd, env=dict(os.environ, UV_PYTHON_DOWNLOADS="never"),
            stdout=subprocess.PIPE, stderr=subprocess.DEVNULL)
    except OSError as e:
        raise _Error(f"cannot run {uv}: {e.strerror or e}") from None
    path = os.fsdecode(found.stdout).strip()
    return path if found.returncode == 0 and path else None


def _export(uv, project, data, args, output):
    """Locks the project and writes its packages to the file output."""
    import subprocess

    requires_python = _table(data, "project").get("requires-python")
    options = ["--project", project, "--format", "pylock.toml",
               "--no-emit-project", "--output-file", output]
    if args.frozen:
        options.append("--frozen")
    else:
        python = _find_cpython(uv, args, requires_python)
        if args.locked or args.dry_run:
            if python is None:
                raise _Error(
                    "uv checks uv.lock with a CPython, and it finds none for "
                    "this project: --frozen uses uv.lock as it is"
                )
            options.append("--locked")
        if python is None and not args.quiet:
            print(f"{_PROG}: uv finds no CPython for this project, so it locks "
                  f"with orochi, and resolves again each time",
                  file=sys.stderr, flush=True)
        options += ["--python", python or _base_executable()]
    for name in ("extra", "group", "no_group", "only_group"):
        for value in getattr(args, name):
            options += ["--" + name.replace("_", "-"), value]
    for name in ("all_extras", "all_groups", "no_dev"):
        if getattr(args, name):
            options.append("--" + name.replace("_", "-"))
    if _run_uv(uv, "export", args, options, stdout=subprocess.DEVNULL) != 0:
        text = "uv did not export the lock file"
        if args.dry_run and not args.frozen:
            text += (" (--dry-run does not write uv.lock: `uv lock` brings it "
                     "up to date, and --frozen uses it as it is)")
        raise _Error(text)


def _needs_cffi(project):
    """The names of the packages of uv.lock that need cffi on this interpreter,
    or None when the project itself does or when there is no such file."""
    from orochi._packaging.markers import Marker

    path = os.path.join(project, "uv.lock")
    if not os.path.exists(path):
        return None
    needs = set()
    for package in _read_toml(path).get("package", []):
        lists = [package.get("dependencies", [])]
        for key in ("optional-dependencies", "dev-dependencies"):
            lists += package.get(key, {}).values()
        for dependency in (d for items in lists for d in items):
            marker = dependency.get("marker")
            # uv writes extras that exclude each other into the markers.
            if dependency["name"] == "cffi" and (
                    not marker or "extra" in marker or Marker(marker).evaluate()):
                if package.get("source", {}).keys() & {"virtual", "editable"}:
                    return None
                needs.add(package["name"])
    return needs


def _base_executable():
    path = getattr(sys, "_base_executable", None) or sys.executable
    if not path:
        raise _Error("sys.executable is empty: the interpreter's path is unknown")
    return path


def _python_of(environment):
    if os.name == "nt":
        return os.path.join(environment, "Scripts", "python.exe")
    return os.path.join(environment, "bin", "python")


def _same_file(a, b):
    try:
        return os.path.samefile(a, b)
    except OSError:
        return False


def _check_environment(environment):
    """Whether there is an environment. One that is not of an orochi of this
    Python version is an error: it is neither changed nor replaced."""
    import subprocess

    try:
        if not os.listdir(environment):
            return False
    except FileNotFoundError:
        if not os.path.islink(environment):
            return False
    except NotADirectoryError:
        pass
    advice = ("it is left as it is; remove it, or name another environment "
              "with UV_PROJECT_ENVIRONMENT")
    if not os.path.isfile(os.path.join(environment, "pyvenv.cfg")):
        raise _Error(f"{environment} is not a virtual environment: {advice}")
    python = _python_of(environment)
    if _same_file(python, _base_executable()):
        return True
    code = ("import sys, importlib.util as u; print(sys.implementation.name, "
            "'%d.%d' % sys.version_info[:2], sys.implementation.name == 'orochi' "
            "and u.find_spec('orochi.sync') is not None)")
    try:
        answer = subprocess.run([python, "-I", "-c", code], stdin=subprocess.DEVNULL,
                                stdout=subprocess.PIPE, stderr=subprocess.DEVNULL)
        words = answer.stdout.decode("ascii", "replace").split()
    except OSError:
        words = []
    if len(words) != 3:
        raise _Error(f"the interpreter of the environment {environment} does "
                     f"not run: {advice}")
    ours = "%d.%d" % sys.version_info[:2]
    if words[:2] != [sys.implementation.name, ours]:
        raise _Error(f"the environment {environment} is one of {words[0]} "
                     f"{words[1]}, not of {sys.implementation.name} {ours}: {advice}")
    if words[2] != "True":
        raise _Error(f"the environment {environment} is one of an older orochi "
                     f"without {_PROG}: {advice}")
    return True


def _is_package(data):
    """Whether uv installs the project itself: tool.uv.package, or else
    whether there is a [build-system]."""
    if not isinstance(_table(data, "project").get("name"), str):
        return False
    package = _table(data, "tool", "uv").get("package")
    return package if isinstance(package, bool) else "build-system" in data


def _state(project):
    """What the state file says of the project as it is now: the files are
    those that uv looks at, too."""
    import hashlib

    files = {}
    for name in ("pyproject.toml", "setup.py", "setup.cfg"):
        try:
            with open(os.path.join(project, name), "rb") as f:
                files[name] = hashlib.sha256(f.read()).hexdigest()
        except OSError:
            pass
    return {"project": project, "files": files}


def _find_installed(scheme, name):
    import json
    import _orochi_install
    from orochi._packaging.utils import canonicalize_name

    found = json.loads(_orochi_install.find_installed(json.dumps(
        {"dirs": [scheme["purelib"], scheme["platlib"]], "names": [name]})))
    if "error" in found:
        raise _Error(found["error"])
    return found["found"].get(canonicalize_name(name))


def _is_current(installed, state):
    import json

    if installed is None:
        return False
    try:
        with open(os.path.join(installed["info_dir"], _STATE), encoding="utf-8") as f:
            return json.load(f) == state
    except (OSError, ValueError):
        return False


def _write_state(installed, state):
    """Writes the state file, and its row of RECORD, with which every
    installer removes it."""
    import json

    info = installed["info_dir"]
    if not installed["record"]:
        return
    with open(os.path.join(info, _STATE), "w", encoding="utf-8") as f:
        json.dump(state, f)
    with open(os.path.join(info, "RECORD"), "a", encoding="utf-8", newline="") as f:
        f.write(f"{os.path.basename(info)}/{_STATE},,\r\n")


def _missing_requirements(requires):
    """Those of the build requirements that the environment does not have."""
    import importlib
    from importlib import metadata
    from orochi._packaging._parser import parse_requirement
    from orochi._packaging.markers import Marker
    from orochi._packaging.specifiers import SpecifierSet

    importlib.invalidate_caches()
    missing = []
    for text in requires:
        try:
            r = parse_requirement(text)
            if r.marker is not None and not Marker(text.partition(";")[2]).evaluate():
                continue
            if SpecifierSet(r.specifier).contains(metadata.version(r.name), prereleases=True):
                continue
        except metadata.PackageNotFoundError:
            pass
        except Exception as e:
            raise _Error(f"build-system.requires of pyproject.toml: {text!r}: {e}") from None
        missing.append(text)
    return missing


def _install_project(project, name, data, args, pip_env):
    """Builds and installs the project with pip."""
    import subprocess

    cmd = [sys.executable, "-P", "-m", "pip", "install", "--no-deps",
           "--disable-pip-version-check", "--no-input"]
    if not args.verbose:
        cmd.append("-q")
    if args.offline:
        # pip gets nothing for an environment of the build: the build runs in
        # the project's environment.
        requires = _table(data, "build-system").get("requires", ["setuptools"])
        missing = _missing_requirements(requires)
        if missing:
            raise _Error(
                f"building {name} needs {', '.join(missing)}, which the environment "
                f"does not have and --offline forbids downloading: sync once without "
                f"--offline, add it to a dependency group of the project, or leave "
                f"the project out with --no-install-project"
            )
        cmd += ["--no-index", "--no-build-isolation"]
    if not args.no_editable:
        cmd.append("--editable")
    cmd.append(project)
    _show(cmd, args)
    if subprocess.run(cmd, env=pip_env).returncode != 0:
        raise _Error(
            f"pip failed to build and install {name}. It downloads the build "
            f"requirements of pyproject.toml; --offline takes those that the "
            f"environment has, and --no-install-project leaves the project out"
        )


def _pip_env(directory):
    """The environment variables with which `python -m pip` runs: the pip of
    the environment, or else that of ensurepip, unpacked into directory."""
    import importlib.util

    if importlib.util.find_spec("pip") is not None:
        return None
    import zipfile
    from importlib import resources

    bundled = resources.files("ensurepip") / "_bundled"
    wheels = [f for f in bundled.iterdir() if f.name.startswith("pip-")]
    if len(wheels) != 1:
        raise _Error("the standard library has no pip, which builds packages: "
                     "install pip into the environment")
    with wheels[0].open("rb") as f, zipfile.ZipFile(f) as z:
        z.extractall(directory)
    path = os.environ.get("PYTHONPATH")
    return dict(os.environ,
                PYTHONPATH=directory + (os.pathsep + path if path else ""))


def _remove(scheme, prefix, keep, args):
    """Removes the packages of the environment that are not in keep, and
    returns their number."""
    import json
    import _orochi_install

    result = json.loads(_orochi_install.remove_others(json.dumps({
        "scheme": scheme,
        "prefix": prefix,
        "cache_tag": sys.implementation.cache_tag,
        "optimization_tag": str(sys.flags.optimize) if sys.flags.optimize else "",
        "pycache_prefix": sys.pycache_prefix or "",
        "keep": sorted(keep),
        "dry_run": args.dry_run,
    })))
    removed = result.get("removed") or []
    if not args.quiet:
        for r in removed:
            print(f"  - {r['name']} {r['version']}")
        for w in result.get("warnings") or []:
            print(f"{_PROG}: warning: {w}", file=sys.stderr)
    if result.get("error"):
        raise _Error(result["error"])
    return len(removed)


def main(argv=None):
    import time

    start = time.perf_counter()
    if argv is None:
        argv = sys.argv[1:]
    args = _parse_args(argv)
    try:
        return _main(args, argv, start)
    except _Error as e:
        print(f"{_PROG}: error: {e}", file=sys.stderr)
        return 1
    except KeyboardInterrupt:
        print(f"{_PROG}: interrupted", file=sys.stderr)
        return 130


def _main(args, argv, start):
    project = _find_project(args.project)
    _check_workspace(project)
    data = _read_toml(os.path.join(project, "pyproject.toml"))
    environment = os.path.normpath(os.path.join(
        project, os.environ.get("UV_PROJECT_ENVIRONMENT") or ".venv"))
    uv = _find_uv()
    exists = _check_environment(environment)
    if exists and not (_install._running_under_virtualenv()
                       and _same_file(sys.prefix, environment)):
        return _run_in(environment, argv)
    if not exists:
        if not args.dry_run:
            if _run_uv(uv, "venv", args, ["--no-project", "--python",
                                          _base_executable(), environment]) != 0:
                raise _Error(f"uv did not make the environment {environment}")
            if not _check_environment(environment):
                raise _Error(f"uv made no environment at {environment}")
            return _run_in(environment, argv)
        if not args.quiet:
            print(f"Would make the environment {environment}", flush=True)
    return _sync(uv, project, data, environment, args, start)


def _run_in(environment, argv):
    """Runs this module with the interpreter of the environment, which is the
    one that orochi.install installs for."""
    import subprocess

    sys.stdout.flush()
    process = subprocess.Popen([_python_of(environment), "-P", "-m", "orochi.sync", *argv])
    while True:
        try:
            return process.wait()
        except KeyboardInterrupt:
            pass  # the process gets the signal too, and says so


def _sync(uv, project, data, environment, args, start):
    import tempfile

    name = None
    if _is_package(data) and not args.no_install_project and not args.only_group:
        name = _table(data, "project")["name"]
    # The real path: the file names local archives relative to itself.
    with tempfile.TemporaryDirectory(prefix="orochi-sync-") as tmp:
        tmp = os.path.realpath(tmp)
        lock = os.path.join(tmp, "pylock.toml")
        _export(uv, project, data, args, lock)

        in_environment = _install._running_under_virtualenv() and _same_file(
            sys.prefix, environment)
        options = _install._parse_args([lock])
        options.prog = _PROG
        options.quiet, options.verbose = args.quiet, args.verbose
        options.offline, options.dry_run = args.offline, args.dry_run
        options.allow_sdist = args.allow_sdist
        if not in_environment:
            options.target = environment  # of a dry run: there is none yet
        pip_env = None

        def pip_environment():
            nonlocal pip_env
            if pip_env is None:
                pip_env = (_pip_env(os.path.join(tmp, "pip")),)
            return pip_env[0]

        options.pip_env = pip_environment
        options.needs_cffi = lambda: _needs_cffi(project)
        packages, changed = _install._main(options, start)

        scheme, prefix = _install._scheme(options.target)
        if name is not None:
            state = _state(project)
            how = "a copy" if args.no_editable else "editable"
            # A copy is made again each time: its sources may have changed.
            if args.no_editable or not _is_current(_find_installed(scheme, name), state):
                changed += 1
                if not args.dry_run:
                    _install_project(project, name, data, args, pip_environment())
                    installed = _find_installed(scheme, name)
                    if installed is not None and not args.no_editable:
                        _write_state(installed, state)
                if not args.quiet:
                    print(f"{'Would install' if args.dry_run else 'Installed'} the "
                          f"project {name} ({how})")

        if not args.inexact and in_environment:
            keep = [*packages, *_KEEP, *_install._built_in()]
            if name is not None:
                keep.append(name)
            removed = _remove(scheme, prefix, keep, args)
            changed += removed
            if removed and not args.quiet:
                print(f"{'Would remove' if args.dry_run else 'Removed'} {removed} "
                      f"package{'s' if removed != 1 else ''}")
    if not changed and not args.quiet:
        print(f"Nothing to do: {environment} is in sync with the lock file")
    return 0


if __name__ == "__main__":
    sys.exit(main())

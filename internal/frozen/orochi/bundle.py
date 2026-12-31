"""Make one executable of a program.

    python -m orochi.bundle [options] -o FILE SCRIPT [ARGS...]
    python -m orochi.bundle [options] -o FILE -m MODULE [ARGS...]

FILE x y does what python SCRIPT ARGS... x y does (or python -m MODULE
ARGS... x y) with this command in this environment. It is a copy of the
orochi command with the program in it: the Python files below the program's
directory, the packages of the virtual environment and what --path and --data
name. It needs nothing else, no Python and no Go.

The work is done by the built-in module _orochi_bundle, in Go.
"""

import os
import sys

_PROG = "orochi.bundle"

# The options with a value: name, name in the request, placeholder and help.
_VALUES = (
    ("--path", "paths", "DIR",
     "put the packages of the folder DIR (site-packages) into FILE too "
     "(repeatable)"),
    ("--data", "data", "PATH",
     "put a file, a folder or the files of a pattern (\"static/*.css\") of the "
     "program's directory into FILE (repeatable)"),
)
_SANDBOX = (
    ("--allow-read", "Read", "PATH", "allow the program to read PATH"),
    ("--allow-write", "Write", "PATH", "to read and write PATH"),
    ("--allow-net", "Net", "HOST[:PORT]",
     "to reach HOST[:PORT], or to serve at it"),
    ("--allow-env", "Env", "NAME",
     "to see the environment variable NAME (or NAME*)"),
)


class _Error(Exception):
    pass


def _parser():
    import argparse

    name = os.path.basename(sys.executable or "") or "python"
    parser = argparse.ArgumentParser(
        prog=f"{name} -m orochi.bundle",
        usage="%(prog)s [options] -o FILE SCRIPT [ARGS...]\n"
              "       %(prog)s [options] -o FILE -m MODULE [ARGS...]",
        description="Make one executable of a program: a copy of this command "
        "with the program and its packages in it. FILE x y does what "
        "\"python SCRIPT ARGS... x y\" does.",
        allow_abbrev=False,
    )
    parser.add_argument("-o", "--output", metavar="FILE",
                        help="the executable to write")
    parser.add_argument("-m", dest="module", metavar="MODULE",
                        help="run a module, as python -m does; ends the options")
    for option, dest, metavar, text in _VALUES:
        parser.add_argument(option, dest=dest, action="append", default=[],
                            metavar=metavar, help=text)
    parser.add_argument(
        "--runtime", metavar="FILE",
        help="put the program into a copy of this orochi command, such as one "
             "for another system, in place of the running one",
    )
    parser.add_argument("-q", "--quiet", action="store_true",
                        help="print only errors")
    sandbox = parser.add_argument_group(
        "sandbox", "run the program in a sandbox, which these options describe "
        "as those of the orochi command do. Each --allow option implies "
        "--sandbox.")
    sandbox.add_argument("--sandbox", action="store_true",
                         help="allow the program nothing but its own files")
    for option, dest, metavar, text in _SANDBOX:
        sandbox.add_argument(option, dest=dest, action="append", default=[],
                             metavar=metavar, help=text + " (repeatable)")
    sandbox.add_argument("--allow-exec", action="store_true",
                         help="to start other programs")
    sandbox.add_argument("--sandbox-log", action="store_true",
                         help="write what the sandbox refuses to standard error")
    sandbox.add_argument("--confine", choices=("none",),
                         help="leave out the confinement by the operating system")
    return parser


def _split(argv):
    """Returns the options of argv, the module, or None, and what follows: the
    script and the program's arguments, or the module's arguments."""
    values = {"-o", "--output", "--runtime", "--confine",
              *(v[0] for v in _VALUES), *(v[0] for v in _SANDBOX)}
    i = 0
    while i < len(argv):
        arg = argv[i]
        if arg == "--":
            return argv[:i], None, argv[i + 1:]
        if arg == "-m":
            return argv[:i], argv[i + 1] if i + 1 < len(argv) else "", argv[i + 2:]
        if arg.startswith("-m"):
            return argv[:i], arg[2:], argv[i + 1:]
        if arg == "-" or not arg.startswith("-"):
            break
        i += 2 if arg in values else 1
    return argv[:i], None, argv[i:]


def _parse_args(argv):
    parser = _parser()
    options, module, rest = _split(sys.argv[1:] if argv is None else list(argv))
    args = parser.parse_args(options)
    args.script = ""
    if module is None:
        if not rest:
            parser.error("give the program: SCRIPT or -m MODULE")
        args.script, *rest = rest
        if args.script == "-":
            parser.error("a program from standard input has no file to put "
                         "into the executable")
    elif not module:
        parser.error("argument -m: expected one argument")
    args.module, args.args = module or "", rest
    if not args.output:
        program = "-m MODULE" if module else "SCRIPT"
        parser.error(f"give -o FILE, in front of {program}: what follows that "
                     "are arguments of the program")
    return args


def _environment():
    """Returns the folders of packages of this virtual environment."""
    site = sys.modules.get("site")
    if site is None or sys.prefix == sys.base_prefix or sys.flags.no_site:
        return []
    return [d for d in site.getsitepackages() if os.path.isdir(d)]


def _left_out(environment, paths):
    """Returns the other folders on sys.path that have modules: python finds
    these, and the executable does not have them."""
    known = {os.path.realpath(p) for p in (os.getcwd(), *environment, *paths)}
    known.add(os.path.realpath(os.path.dirname(os.__file__)))
    found = []
    for path in sys.path:
        real = os.path.realpath(path)
        if real in known or not os.path.isdir(real):
            continue
        known.add(real)
        try:
            names = os.listdir(real)
        except OSError:
            continue
        if any(name.endswith((".py", ".dist-info")) for name in names):
            found.append(path)
    return found


def _sandbox(args):
    import _orochi_bundle

    for option, dest, check in (
        ("--allow-net", "Net", _orochi_bundle.check_host),
        ("--allow-env", "Env", _orochi_bundle.check_variable),
    ):
        for value in getattr(args, dest):
            if problem := check(value):
                raise _Error(f"{option} {value}: {problem}")
    lists = {dest: getattr(args, dest) for _, dest, _, _ in _SANDBOX}
    for option, dest, _, _ in _SANDBOX:
        if "" in lists[dest]:
            raise _Error(f"{option} needs a value")
    flags = {"Exec": args.allow_exec, "Log": args.sandbox_log,
             "NoConfine": args.confine is not None}
    if not (args.sandbox or any(lists.values()) or any(flags.values())):
        return None
    return lists | flags


def _main(args):
    import json

    import _orochi_bundle

    environment = _environment()
    request = {
        "output": args.output,
        "script": args.script,
        "module": args.module,
        "args": args.args,
        "paths": args.paths,
        "data": args.data,
        "runtime": args.runtime or "",
        "environment": environment,
        "sandbox": _sandbox(args),
    }
    text = json.dumps(request, ensure_ascii=False)
    try:
        text.encode()
    except UnicodeEncodeError:
        raise _Error("an argument is not valid UTF-8") from None
    result = json.loads(_orochi_bundle.run(text))
    if not args.quiet:
        sys.stderr.write(result["log"])
        for path in _left_out(environment, args.paths):
            print(f"{_PROG}: the modules of {path}, which is on sys.path, are "
                  f"not in the executable: --path {path} puts them in",
                  file=sys.stderr)
    if "error" in result:
        raise _Error(result["error"])


def main(argv=None):
    args = _parse_args(argv)
    try:
        _main(args)
        return 0
    except _Error as e:
        print(f"{_PROG}: error: {e}", file=sys.stderr)
        return 1
    except KeyboardInterrupt:
        print(f"{_PROG}: interrupted", file=sys.stderr)
        return 130


if __name__ == "__main__":
    sys.exit(main())

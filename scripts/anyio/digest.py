"""Take a new version of AnyIO in.

    orochi scripts/anyio/digest.py SITE [OLDER_SITE]

SITE and OLDER_SITE are directories with an anyio each (pip install --target).
orochi's servers replace AnyIO's function for threads when they know its source text
(internal/frozen/orochi/_anyio.py); with a text that they do not know, AnyIO's own
function runs, at the speed that it has with any event loop. The script says whether SITE
is known, prints its digest, and what has changed since OLDER_SITE. It runs on
CPython too.

When a new version is not known:

1. Read the differences. Those in run_sync_in_worker_thread, submit, run, _run_job
   and _report_result are changes of what the replacement does itself: it must do the
   same. In the others look for names that _anyio.py uses: _borrowers, _wait_queue
   and _total_tokens of the limiter, _cancel_called, _shield and _parent_scope of the
   scopes, current_token and current_cancel_scope of threadlocals, _task_states.
2. Add the digest beside the others in _anyio.py, with the wait that this version has,
   and regenerate the frozen code (go generate ./internal/frozen).
3. Add the version to TestAnyIOThreads, and run it with SITE in $OROCHI_ASGI_SITES: it
   compares with CPython.
"""

import difflib
import importlib.util
import json
import os
import subprocess
import sys

DRIVER = os.path.join(os.path.dirname(os.path.abspath(__file__)), "../../internal/frozen/orochi/_anyio.py")


def look(site):
    """In a child, whose sys.path has the site: what the driver finds there."""
    sys.path.insert(0, site)
    from importlib.metadata import version

    import anyio._backends._asyncio as backend
    spec = importlib.util.spec_from_file_location("_anyio", DRIVER)
    driver = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(driver)
    found = driver.digest(backend)
    known = found in (value for name, value in vars(driver).items() if name.endswith("_THREADS"))
    return {"version": version("anyio"), "digest": found, "known": known, "texts": driver.texts(backend)}


def main():
    if len(sys.argv) == 3 and sys.argv[1] == "--look":
        print(json.dumps(look(sys.argv[2])))
        return 0
    if len(sys.argv) not in (2, 3):
        print(__doc__)
        return 2
    seen = []
    for site in sys.argv[1:]:
        child = subprocess.run([sys.executable, "-B", __file__, "--look", site], capture_output=True, text=True)
        if child.returncode:
            print(f"{site}: the functions are not there as they were:\n{child.stderr}")
            return 1
        seen.append(json.loads(child.stdout.splitlines()[-1]))
        print("AnyIO {version}: {digest} {0}".format("known" if seen[-1]["known"] else "NOT KNOWN", **seen[-1]))
    if len(seen) == 2:
        new, old = seen[0]["texts"], seen[1]["texts"]
        for name in sorted(new.keys() | old.keys()):
            sys.stdout.writelines(line.rstrip("\n") + "\n" for line in difflib.unified_diff(
                old.get(name, "").splitlines(), new.get(name, "").splitlines(),
                f"{name} {seen[1]['version']}", f"{name} {seen[0]['version']}", lineterm=""))
    return not seen[0]["known"]


if __name__ == "__main__":
    sys.exit(main())

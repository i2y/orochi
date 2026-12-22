"""The driver of orochi's WSGI server (the Go package wsgi).

Each interpreter of the server runs serve() in its main thread, from its start
to its end. The requests run in Go code (internal/web/wsgi), which calls the
application; worker is its object.
"""

import threading
from wsgiref.util import FileWrapper

from orochi import _web


def serve(worker, name, factory, threads):
    try:
        app = _web.load(name, factory)
    except Exception as exc:
        worker.fail(_web.text(exc))
        return
    except SystemExit as exc:
        worker.fail(f"the application left with SystemExit: {exc}")
        return

    def log_error(text, exc):
        worker.log(f"{text}\n{_web.text(exc)}")

    worker.start(app, log_error, FileWrapper)
    if threads == 1:
        worker.run()
        return
    # Daemons, so that one that does not end does not hold up the end of an
    # interpreter that is interrupted. Otherwise the join waits for all.
    pool = [threading.Thread(target=worker.run, name=f"wsgi_{i}", daemon=True)
            for i in range(threads)]
    for thread in pool:
        thread.start()
    for thread in pool:
        thread.join()

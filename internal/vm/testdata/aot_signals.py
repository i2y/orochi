# The handlers of signals that arrive while compiled code of any kind runs.
# They are not in aot_frames.py, because several interpreters run that program
# at the same time, and what a signal does belongs to the whole process.
import signal


def signalled(n):
    got = []
    signal.signal(signal.SIGUSR1, lambda sig, frame: got.append((frame.f_code.co_name, frame.f_locals["i"])))
    for i in range(n):
        if i % 2:
            signal.raise_signal(signal.SIGUSR1)
    signal.signal(signal.SIGUSR1, signal.SIG_DFL)
    return got


print(signalled(5))


def handler_raises(n):
    def handler(sig, frame): raise TimeoutError(frame.f_locals["i"])
    signal.signal(signal.SIGUSR1, handler)
    out = []
    for i in range(n):
        try:
            if i == 2:
                signal.raise_signal(signal.SIGUSR1)
            out.append(i)
        except TimeoutError as e:
            out.append(repr(e))
    signal.signal(signal.SIGUSR1, signal.SIG_DFL)
    return out


print(handler_raises(4))

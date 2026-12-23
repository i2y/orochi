# Greenlets with what belongs to a thread: locks, thread-local data, blocking
# calls, and many threads that have greenlets each.
import io
import queue
import sys
import threading
import time
import traceback
import greenlet

G = greenlet.greenlet
main = greenlet.getcurrent()

lock, rlock = threading.Lock(), threading.RLock()


def locks():
    rlock.acquire()
    lock.acquire()
    main.switch()
    lock.release()
    return rlock._is_owned()


g = G(locks)
g.switch()
print(lock.locked(), rlock._is_owned(), rlock.acquire(blocking=False), g.switch())
rlock.release()
rlock.release()

local = threading.local()
local.x = 1
main_id = threading.get_ident()
print(G(lambda: (local.x, threading.current_thread() is threading.main_thread(), threading.get_ident() == main_id)).switch())


def many(n):
    me = greenlet.getcurrent()

    def body(i):
        for k in range(20):
            i += me.switch(i)
        return i
    gs = [G(body) for i in range(10)]
    for i, g in enumerate(gs):
        g.switch(i)
    for k in range(19):
        for g in gs:
            g.switch(k)
        if k % 5 == n % 5:
            time.sleep(0)
    results[n] = [g.switch(1) for g in gs]


results = {}
threads = [threading.Thread(target=many, args=(n,)) for n in range(16)]
for t in threads:
    t.start()
for t in threads:
    t.join()
print(len(results), {tuple(v) for v in results.values()})


# Two threads whose greenlets wait for each other.
def server():
    def handles(n):
        while (x := requests.get()) is not None:
            answers.put((n, x * 2))
            greenlet.getcurrent().parent.switch()
    gs = [G(handles) for i in range(3)]
    for i in range(3):
        gs[i].switch(i)
    while not all(g.dead for g in gs):
        for g in gs:
            g.switch()


requests, answers = queue.Queue(), queue.Queue()
t = threading.Thread(target=server)
t.start()


def client(x):
    requests.put(x)
    return answers.get()


print([G(client).switch(i) for i in range(7)])
for i in range(3):
    requests.put(None)
t.join()


# A file whose raw reads switch, in the middle of a buffered read.
class Raw(io.RawIOBase):
    def readable(self):
        return True

    def readinto(self, b):
        x = main.switch("readinto")
        b[:len(x)] = x
        return len(x)


def reads():
    with io.BufferedReader(Raw()) as f:
        return f.read(6)


g = G(reads)
print(g.switch(), g.switch(b"abc"), g.switch(b"def"))


# The stack ends where the greenlet begins.
def dumps():
    print([f.name for f in traceback.extract_stack()])
    return sorted(f.f_code.co_name for f in sys._current_frames().values())


print(G(dumps).switch())

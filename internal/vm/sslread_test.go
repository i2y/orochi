//go:build !orochi_nossl

package vm

import "testing"

// The ciphertext comes in pieces that end anywhere in a record, also within
// its header and within the session tickets, and the reads take any size.
func TestSSLReadOfPiecesSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, sslMemoryBIOPrelude+`
import hashlib, random
def want(f, *args):
    try: return f(*args)
    except ssl.SSLWantReadError: return 'want'
for version in (ssl.TLSVersion.TLSv1_2, ssl.TLSVersion.TLSv1_3):
    for seed in range(6):
        rnd = random.Random(seed)
        ctx = ssl.SSLContext(ssl.PROTOCOL_TLS_CLIENT); ctx.load_verify_locations(base + 'pycacert.pem')
        ctx.minimum_version = ctx.maximum_version = version
        # GCM with TLS 1.2 too, so that the records have the same sizes.
        ctx.set_ciphers('ECDHE-RSA-AES128-GCM-SHA256')
        si, so, ci, co = (ssl.MemoryBIO() for _ in range(4))
        s = S.wrap_bio(si, so, server_side=True); c = ctx.wrap_bio(ci, co, server_hostname='localhost')
        for _ in range(4):
            want(c.do_handshake); si.write(co.read())
            want(s.do_handshake)
            if c.version() is None or _ < 2: ci.write(so.read(10 ** 6))
        while want(s.do_handshake) or want(c.do_handshake): pass
        # What the server sends after its handshake arrives in pieces too.
        sent = b''.join(bytes([i % 251]) * rnd.choice((0, 1, 5, 100, 5000, 16383, 16384, 16385, 40000)) for i in range(12))
        at = 0
        while at < len(sent):
            n = rnd.choice((1, 7, 3000, 16384, 50000)); s.write(sent[at:at + n]); at += n
        wire = so.read()
        got, wants, zero = hashlib.sha256(), 0, 0
        mem = bytearray(20000); total = 0
        while wire:
            n = rnd.choice((1, 3, 5, 6, 600, 16000, 16406, 60000)); ci.write(wire[:n]); wire = wire[n:]
            while True:
                size = rnd.choice((1, 10, 5000, 16384, 100000))
                if rnd.random() < .3:
                    r = want(c.read, min(size, len(mem)), mem)
                    if r != 'want': r = bytes(mem[:r])
                else:
                    r = want(c.read, size)
                if r == 'want': break
                got.update(r); total += len(r)
        print(version.name, seed, total == len(sent), got.digest() == hashlib.sha256(sent).digest(), c.pending(), show(c.read, 5))
        # The same after the end: data, then close_notify in two pieces.
        s.write(b'the end'); show(s.unwrap); wire = so.read()
        ci.write(wire[:-3]); print(show(c.read, 100), show(c.read, 100), c.pending())
        ci.write(wire[-3:]); print(show(c.read, 100), show(c.read, 100))
        print(show(c.unwrap)); si.write(co.read()); print(show(s.read, 1), show(s.unwrap))
`)
}

// A read that waits for input goes on in the call that comes next: another
// read, one into a buffer, or unwrap.
func TestSSLReadGoesOnSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, sslMemoryBIOPrelude+`
def new():
    a, b, s, c = pair()
    handshake(s, c); show(c.read)
    return a, b, s, c
a, b, s, c = new()
print(show(s.read, 5), show(s.read, 5, bytearray(5)), s.pending())
c.write(b'0123456789'); m = bytearray(4)
print(s.pending(), s.read(1, m), m, s.pending(), s.read(0), s.read(3), s.read(-1, m), m, s.read(9), show(s.read, 9))
# The peer's data comes while unwrap waits for its close_notify.
a, b, s, c = new()
print(show(s.read, 5), show(s.unwrap), show(s.unwrap))
c.write(b'late'); print(show(s.unwrap), show(s.read, 10), show(s.unwrap))
a, b, s, c = new()
print(show(s.read, 5), show(s.unwrap)); print(show(c.read, 5), show(c.unwrap)); print(show(s.read, 5), show(s.unwrap))
# The end of the input, with and without a part of a record before it.
for part in (0, 3, 20):
    a, b, s, c = new()
    print(show(s.read, 5)); c.write(b'x' * 30)
    if part:
        w = a.read(); a.write(w[:part]); print(show(s.read, 5))
    a.write_eof()
    print([show(s.read, 40) for _ in range(3)], show(s.write, b'1'), show(s.unwrap))
# A record that is not one, and one that was changed.
for bad in (b'GET / HTTP/1.0\r\n\r\n', b'\x17\x03\x03\xff\xff' + b'x' * 20, None):
    a, b, s, c = new()
    print(show(s.read, 5)); c.write(b'abc'); 
    if bad is None:
        w = bytearray(a.read()); w[-1] ^= 1; bad = w
        a.write(bad)
    else:
        s.read(3); a.write(bad)
    print(show(s.read, 5)[0], show(s.read, 5)[0], show(s.write, b'1')[0], show(s.unwrap)[0])
`)
}

// A MemoryBIO holds what was written and not read, whatever the sizes are.
func TestMemoryBIORandomSizesSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import random, ssl
for seed in range(20):
    rnd = random.Random(seed); b = ssl.MemoryBIO(); model = b''; k = 0
    most = rnd.choice((10, 5000, 70000))
    for _ in range(300):
        if rnd.random() < .5:
            k += 1; d = bytes([k % 256]) * rnd.randrange(most); model += d
            assert b.write(d) == len(d)
        else:
            n = rnd.choice((-1, 0, 1, rnd.randrange(most), rnd.randrange(most)))
            if rnd.random() < .8 and n < 0: n = 100
            r = b.read(n) if n >= 0 else b.read()
            want = model[:n] if n >= 0 else model
            assert r == want; model = model[len(want):]
        assert b.pending == len(model)
    print(seed, b.pending, b.eof, b.read() == model, b.pending)
`)
}

// Threads read one SSLObject while another gives it its input: each record goes
// to one of them, and a read raises SSLWantReadError only when no input is
// left. (OpenSSL's objects are not for several threads at once, so the output
// is checked here.)
func TestSSLObjectReadersAndFeeder(t *testing.T) {
	stdout, stderr, status := runOrochi(sslMemoryBIOPrelude + `
import threading, time
for turn in range(3):
    si, so, ci, co = (ssl.MemoryBIO() for _ in range(4))
    s = S.wrap_bio(si, so, server_side=True); c = C.wrap_bio(ci, co, server_hostname='localhost')
    for _ in range(4):
        show(c.do_handshake); si.write(co.read()); show(s.do_handshake); ci.write(so.read())
    for i in range(3000): s.write(b'%04d' % i)
    wire = so.read(); got = []; errors = []; over = threading.Event()
    def reader():
        mine = []
        while True:
            last = over.is_set()
            try: mine.append(c.read(4))
            except ssl.SSLWantReadError:
                if last: break
                time.sleep(0)
            except Exception as e: errors.append(repr(e)); break
        got.append(mine)
    ts = [threading.Thread(target=reader) for _ in range(4)]
    for t in ts: t.start()
    for i in range(0, len(wire), 777): ci.write(wire[i:i + 777])
    over.set()
    for t in ts: t.join()
    print(errors, sorted(sum(got, [])) == [b'%04d' % i for i in range(3000)])
`)
	if stdout != "[] True\n[] True\n[] True\n" || status != 0 {
		t.Errorf("status %d\n%s\n%s", status, stdout, stderr)
	}
}

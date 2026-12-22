package vm

import "testing"

// Threads share an iterator of os.scandir: each entry goes to one of them, and
// close() in one thread while another reads ends the iteration there.
// CPython 3.15.3 has no lock here and can crash, so the program checks itself.
func TestScandirThreads(t *testing.T) {
	out, stderr, status := runOrochi(`import os, sys, tempfile, threading
interval = sys.getswitchinterval()
sys.setswitchinterval(1e-6)
try:
    with tempfile.TemporaryDirectory() as d:
        names = {f'file-{i:04}' for i in range(600)}
        for name in names:
            os.close(os.open(os.path.join(d, name), os.O_CREAT | os.O_WRONLY))
        dirfd = os.open(d, os.O_RDONLY)
        for arg in (d, os.fsencode(d), dirfd):
            for close_after in (None, 0, 5, 100):
                bad = []
                for repeat in range(8):
                    it = os.scandir(arg)
                    got = [[] for _ in range(6)]
                    start = threading.Barrier(6)
                    def read(mine):
                        start.wait()
                        try:
                            for entry in it:
                                mine.append(os.fsdecode(entry.name))
                                if len(mine) == close_after:
                                    it.close()
                        except BaseException as e:
                            bad.append((type(e).__name__, str(e)))
                    threads = [threading.Thread(target=read, args=(g,)) for g in got]
                    for th in threads: th.start()
                    if close_after == 0:
                        it.close()
                    for th in threads: th.join()
                    seen = [n for g in got for n in g]
                    if len(seen) != len(set(seen)) or not set(seen) <= names:
                        bad.append('names')
                    if close_after is None and set(seen) != names:
                        bad.append('missing')
                    bad.extend(list(it))
                    it.close()
                print(type(arg).__name__, close_after, bad[:3])
        os.close(dirfd)
finally:
    sys.setswitchinterval(interval)
`)
	want := ""
	for _, arg := range []string{"str", "bytes", "int"} {
		for _, closeAfter := range []string{"None", "0", "5", "100"} {
			want += arg + " " + closeAfter + " []\n"
		}
	}
	if status != 0 || out != want {
		t.Errorf("status %d\n%s\n%.3000s", status, out, stderr)
	}
}

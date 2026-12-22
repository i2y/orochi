package vm

import "testing"

// TestTokenizerIterRunning checks a readline, a warning and another thread
// that take a token of a TokenizerIter while it is at work. It checks orochi's
// own result: CPython 3.14.6 crashes in some of these programs.
func TestTokenizerIterRunning(t *testing.T) {
	stdout, stderr, status := runOrochi(`
import _tokenize, threading, warnings
def take(it):
    try: return next(it)
    except (ValueError, StopIteration, MemoryError) as e: return repr(e)
def words(it): return [t[1] for t in it]

def readline():
    print(take(it))
    return next(lines)
lines = iter(['a = 1\n', 'f"""{b\n', '}"""\n', '(c,\n', 'd)\n'])
it = _tokenize.TokenizerIter(readline, extra_tokens=True)
print(words(it), take(it))

def show(*args): print('warning', take(it))
warnings.simplefilter('always'); warnings.showwarning = show
it = _tokenize.TokenizerIter(iter(['1if x else 2\n', '0x1for\n']).__next__, extra_tokens=False)
print(words(it), take(it))

def readline():
    inside.set(); go.wait(30)
    return next(lines)
lines = iter(['a = 1\n', 'b\n'])
inside, go = threading.Event(), threading.Event()
it = _tokenize.TokenizerIter(readline, extra_tokens=True)
out = []
t = threading.Thread(target=lambda: out.append(words(it)))
t.start(); inside.wait(30)
print(take(it)); go.set(); t.join()
print(out, take(it))

def readline():
    if fail: raise fail.pop()
    return next(lines)
lines = iter(['a\n']); fail = [KeyError(1)]
it = _tokenize.TokenizerIter(readline, extra_tokens=True)
try: next(it)
except KeyError as e: print(repr(e))
print(take(it))
`)
	const running = "ValueError('TokenizerIter already executing')\n"
	const want = running + running + running + running + running + running +
		`['a', '=', '1', '\n', 'f"""', '{', 'b', '\n', '}', '"""', '\n', '(', 'c', ',', '\n', 'd', ')', '\n', ''] StopIteration('EOF')
warning ` + running + `warning ` + running + `['1', 'if', 'x', 'else', '2', '', '0x1f', 'or', '', ''] StopIteration('EOF')
` + running + `[['a', '=', '1', '\n', 'b', '\n', '']] StopIteration('EOF')
KeyError(1)
MemoryError()
`
	if status != 0 || stderr != "" || stdout != want {
		t.Errorf("exit status %d, stderr:\n%sstdout differs:\n%s", status, stderr, lineDiff(stdout, want))
	}
}

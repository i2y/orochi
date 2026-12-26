package orochi

import (
	"context"
	"errors"
	"runtime"
	"testing"
	"time"
)

// xmlLimitsSetup has the documents of the tests below. Parsing them runs no
// Python code between the start and the end. laughs(n) expands to 10**n copies
// of what it gets.
const xmlLimitsSetup = `
import io, operator, pyexpat, xml.etree.ElementTree as ET
def laughs(n, last=b'0123456789', dtd=b''):
    names = b'abcdefghijklmnopqrst'
    e = b''.join(b'<!ENTITY %c "%s">' % (names[i + 1], b'&%c;' % names[i] * 10) for i in range(n))
    return b'<!DOCTYPE r [' + dtd + b'<!ENTITY a "' + last + b'">' + e + b']><r>&%c;</r>' % names[n]
def defaults(n):
    return b'<!ATTLIST x ' + b''.join(b'a%d CDATA ""\n' % i for i in range(n)) + b'>'
def parser(limits=True):
    p = pyexpat.ParserCreate()
    if not limits:
        p.SetBillionLaughsAttackProtectionActivationThreshold(2**64 - 1)
    return p
class Empty: pass
def again(p):
    # What a parser does after an interrupt.
    if p is None: return ''
    try: p.Parse(b'<y/>') if hasattr(p, 'Parse') else p.feed(b'<y/>')
    except (pyexpat.ExpatError, ET.ParseError): return 'error'
    return 'goes on'
short = b'<r>' + b'<x/>' * 300_000 + b'</r>'
many = b'<!DOCTYPE r [' + defaults(2000) + b']><r>' + b'<x/>' * 500 + b'</r>'
`

// TestMaxStepsXML checks that a step budget ends a parse that calls no Python
// code: its tokens, the entities that it expands, and the default attributes of
// its elements count, and each 1 MiB of one long token. The parser then refuses
// to go on, or goes on after the last piece that it parsed.
func TestMaxStepsXML(t *testing.T) {
	it := startTestInterpreter(t, promptly)
	defer closeTestInterpreter(t, it)
	if err := it.Exec(context.Background(), xmlLimitsSetup); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct{ name, setup, src string }{
		{"tokens", "p = parser()", "p.Parse(short, True)"},
		{"str", "p = parser(); s = short.decode()", "p.Parse(s, True)"},
		{"file", "p = parser(); f = io.BytesIO(short)", "p.ParseFile(f)"},
		{"entities", "p = parser(limits=False); d = laughs(5)", "p.Parse(d, True)"},
		{"defaults", "p = parser()", "p.Parse(many, True)"},
		{"text", "p = parser(); d = b'<r>' + bytes([97]) * (8 << 20)", "p.Parse(d)"},
		{"comment", "p = parser(); d = b'<!--' + bytes([97]) * (8 << 20)", "p.Parse(d)"},
		{"XMLParser", "p = ET.XMLParser(target=Empty())", "p.feed(short)"},
		{"XMLParser with a tree", "p = ET.XMLParser()", "p.feed(short)"},
		{"XMLParser with defaults", "p = ET.XMLParser(target=Empty())", "p.feed(many)"},
		{"fromstring", "", "ET.fromstring(short)"},
		{"iterparse", "i = ET.iterparse(io.BytesIO(short), ['pi'])", "list(i)"},
	} {
		t.Run(test.name, func(t *testing.T) {
			err, _ := runWithBudget(t, it, "p = None\n"+test.setup, test.src, 12_000)
			checkInterrupted(t, err, ErrMaxSteps)
			want := "error"
			switch test.name {
			case "fromstring", "iterparse":
				want = ""
			case "comment":
				want = "goes on"
			}
			if got := evalString(t, it, "again(p)"); got != want {
				t.Errorf("after the interrupt again(p) = %q, want %q", got, want)
			}
		})
	}
}

// TestRunCancelXML checks that the end of a Run's context ends a parse that
// calls no Python code any more and has no end of its own for years: a host
// function ends the context at the first element.
func TestRunCancelXML(t *testing.T) {
	it := startTestInterpreter(t, promptly)
	defer closeTestInterpreter(t, it)
	if err := it.Exec(context.Background(), xmlLimitsSetup); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct{ name, setup, src string }{
		{"entities", "d = laughs(16)", "p = parser(limits=False)\np.StartElementHandler = stop\np.Parse(d, True)\n"},
		{"defaults", "d = laughs(16, b'<x/>', defaults(100))", "p = parser(limits=False)\np.EndDoctypeDeclHandler = stop\np.Parse(d, True)\n"},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var err error
			mustReturn(t, "the Run", func() {
				err = it.Run(ctx, func(th *Thread) error {
					// The context ends, and no exception comes from the call.
					if err := setMain(th, "stop", cancel); err != nil {
						return err
					}
					if err := th.Exec(test.setup); err != nil {
						return err
					}
					return th.Exec(test.src)
				})
			})
			checkInterrupted(t, err, context.Canceled)
			if got := evalString(t, it, "again(p)"); got != "error" {
				t.Errorf("after the interrupt the parser %s", got)
			}
		})
	}
}

// TestCloseContextXML checks that CloseContext returns while a daemon thread is
// in such a parse, and so has the GIL.
func TestCloseContextXML(t *testing.T) {
	it := startTestInterpreter(t, promptly)
	begun := make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- it.Run(ctx, func(th *Thread) error {
			if err := setMain(th, "begin", func() { close(begun) }); err != nil {
				return err
			}
			return th.Exec(xmlLimitsSetup + `
import threading
def f():
    p = parser(limits=False)
    p.StartElementHandler = begin
    p.Parse(laughs(16), True)
threading.Thread(target=f, daemon=True).start()
threading.Event().wait()
`)
		})
	}()
	select {
	case <-begun:
	case err := <-done:
		t.Fatalf("the Run ended before the parse: %v", err)
	}
	cancel()
	mustReturn(t, "the Run", func() { checkInterrupted(t, <-done, context.Canceled) })
	mustReturn(t, "CloseContext", func() {
		if err := it.closeContext(ctx, 0); err != nil && !errors.Is(err, context.Canceled) {
			t.Error(err)
		}
	})
}

// setMain puts a host function that calls f into the __main__ module.
func setMain(th *Thread, name string, f func()) error {
	fn := Func(name, func(*Thread, Args) (Object, error) {
		f()
		return None, nil
	})
	return th.SetAttr(th.Main(), name, th.wrap(th.interp.makeHostFunction(th.ts, th.Main().value, fn)))
}

// mustReturn calls f and fails the test when it does not return.
func mustReturn(t *testing.T, what string, f func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { defer close(done); f() }()
	select {
	case <-done:
	case <-time.After(time.Minute):
		buf := make([]byte, 1<<20)
		t.Fatalf("%s does not return\n%s", what, buf[:runtime.Stack(buf, true)])
	}
}

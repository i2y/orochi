package vm

import "testing"

// TestSreRepeatTailsSameAsCPython runs repeats of one character whose tail
// starts with a character or a set, behind marks or not, at the places where
// the engine skips positions of the tail.
func TestSreRepeatTailsSameAsCPython(t *testing.T) {
	t.Parallel()
	checkSreProgram(t, `
import re
items = ['.', '[a-c]', '[^b]', r'\w', 'a', r'[^\n]', '[a-c\u3042]', r'\S']
repeats = ['*', '+', '?', '{2}', '{1,2}', '{2,3}', '{0,2}', '*?', '+?', '??', '{1,2}?', '{2,3}?', '{2,}?', '*+', '++', '{1,2}+']
tails = ['', 'b', '(b)', '()b', '[bc]', '([bc])', '(?:b|c)', '[^a]', '(?:(b)|(c))$', '$', r'\b', r'(?P<x>\n)', '(?=b)', '\u3042', '[\u3042-\u3045]', r'(b)\1', '(?:)']
texts = ['', 'a', 'b', 'ab', 'aab', 'abab', 'aaab\n', 'cab\nabc', 'aaaaaaaaaaaaaaaaaaaaaaaab', 'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaac',
         'a\u3042b', '\u3042\u3043ab\u3042', 'ab\U0001f600b', '\xe9ab\xe9', 'x' * 40 + 'b' + 'y' * 40]
# A repeat in a repeat takes exponential time in long texts.
short = [s for s in texts if len(s) < 10]
def spans(m):
    return m and ([m.span(i) for i in range(m.re.groups + 1)], m.lastindex)
for item in items:
    for repeat in repeats:
        for tail in tails:
            for source, subjects in ((item + repeat + tail, texts), ('(' + item + repeat + ')' + tail, texts), ('(?:(' + item + repeat + ')' + tail + ')+', short)):
                try:
                    p = re.compile(source)
                except re.error as e:
                    print(ascii(source), e)
                    continue
                print(ascii(source), [(spans(p.match(s)), spans(p.fullmatch(s)), [spans(m) for m in p.finditer(s)], spans(p.search(s, 1, len(s) - 1))) for s in subjects])
`, sreEnv())
}

// TestSreIndex compares sre_index with a plain search.
func TestSreIndex(t *testing.T) {
	testSreIndex[uint8](t)
	testSreIndex[uint16](t)
	testSreIndex[uint32](t)
}

func testSreIndex[T ucs](t *testing.T) {
	for size := range 40 {
		win := make([]T, size)
		if got := sre_index(win, 1); got != size {
			t.Errorf("%d characters: found at %d", size, got)
		}
		for at := size - 1; at >= 0; at-- {
			win[at] = 1
			if got := sre_index(win, 1); got != at {
				t.Errorf("%d characters: found at %d, not %d", size, got, at)
			}
		}
	}
}

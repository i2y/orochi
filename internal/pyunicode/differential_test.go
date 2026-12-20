package pyunicode

import (
	"compress/gzip"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"

	"github.com/i2y/orochi/internal/cpytest"
)

const fixtureScript = `
import gzip, random, struct, unicodedata
old = unicodedata.ucd_3_2_0
out = bytearray()
def u8(x): out.append(x)
def u32(x): out.extend(x.to_bytes(4, 'little'))
def f64(x): out.extend(struct.pack('<d', x))
def cp24(x): out.extend(x.to_bytes(3, 'little'))
def text(s):
    b = s.encode('utf-8')
    u8(len(b)); out.extend(b)
def seqtok(s, base):
    if s == base: u8(0)
    else:
        u8(len(s))
        for c in s: cp24(ord(c))
def seq(s):
    u8(len(s))
    for c in s: cp24(ord(c))
def numeric(db, ch):
    x = db.numeric(ch, None)
    if x is None: u8(0)
    else: u8(1); f64(x)
def decimal(db, ch):
    x = db.decimal(ch, None)
    u8(255 if x is None else x)
def digit(db, ch):
    x = db.digit(ch, None)
    u8(255 if x is None else x)
forms = ('NFC', 'NFKC', 'NFD', 'NFKD')
methods = ('lower', 'upper', 'title', 'casefold', 'swapcase', 'capitalize')
preds = ('isalpha', 'isdecimal', 'isdigit', 'isnumeric', 'isprintable', 'isspace', 'islower', 'isupper', 'istitle', 'isidentifier')
for x in range(0x110000):
    ch = chr(x)
    flags = 0
    for bit, name in enumerate(preds):
        if getattr(ch, name)(): flags |= 1 << bit
    if ch.splitlines() == ['']:
        flags |= 1 << 10  # _PyUnicode_IsLinebreak, observed through splitlines
    u32(flags)
    for name in methods: seqtok(getattr(ch, name)(), ch)
    sigma = '\u03a3'
    probes = ('A' + ch + sigma, '1' + ch + sigma, 'A' + sigma + ch,
              'A' + sigma + ch + 'A', 'A' + sigma + ch + '1')
    for probe in probes: seqtok(probe.lower(), probe)
    title_probe = 'a' + ch + 'a'
    seqtok(title_probe.title(), title_probe)
    for db in (unicodedata, old):
        text(db.category(ch)); text(db.bidirectional(ch))
        u8(db.combining(ch)); u8(db.mirrored(ch)); text(db.east_asian_width(ch))
        text(db.decomposition(ch)); decimal(db, ch); digit(db, ch); numeric(db, ch)
        text(db.name(ch, ''))
    for db in (unicodedata, old):
        bits = 0
        for bit, form in enumerate(forms):
            if db.is_normalized(form, ch): bits |= 1 << bit
        u8(bits)
        for form in forms: seqtok(db.normalize(form, ch), ch)

with gzip.open('.cache/pyunicode-cpython.gz', 'wb', compresslevel=6) as f:
    f.write(out)
main_size = len(out)
out = bytearray()

# Canonical composition pairs, a broader starter x combining-mark matrix, and
# randomized mixtures of jamo, combining classes and composition exclusions.
pairs = set()
exclusions = []
marks = []
for x in range(0x110000):
    ch = chr(x)
    if unicodedata.combining(ch): marks.append(x)
    d = unicodedata.decomposition(ch)
    if d and not d.startswith('<'):
        ds = [int(p, 16) for p in d.split()]
        if len(ds) == 2:
            pairs.add(tuple(ds))
            if unicodedata.normalize('NFC', ''.join(map(chr, ds))) != ch:
                exclusions.append(x)
starters = [0x41, 0x45, 0x4f, 0x61, 0x1100, 0x1101, 0x1161, 0x1175, 0xac00, 0xac01,
            0x391, 0x3b1, 0x5d0, 0x627, 0x905, 0x304b, 0x30ab, 0x1e0a, 0x212b, 0x20]
for p in pairs:
    if len(starters) >= 40: break
    if p[0] not in starters: starters.append(p[0])
cases = set(pairs)
for base in starters:
    for mark in marks:
        cases.add((base, mark))
rng = random.Random(20261209)
jamo = list(range(0x1100, 0x1200)) + list(range(0xac00, 0xd7a4, 97))
pool = jamo + marks + exclusions + [0x41, 0x61, 0x300, 0x301, 0x327, 0x334, 0x200d, 0x1f600]
for _ in range(3000):
    cases.add(tuple(rng.choice(pool) for _ in range(rng.randrange(1, 31))))
# Long reverse-ordered combining runs exercise the counting-sort canonical
# ordering path (the insertion-sort path is used below twenty code points).
ordered_marks = sorted(marks, key=lambda c: unicodedata.combining(chr(c)))
cases.add(tuple(list(reversed(ordered_marks[:24]))))
cases.add(tuple(list(reversed(ordered_marks[-24:]))))
cases.add(tuple([0x41] + list(reversed(ordered_marks[:30]))))

cases = sorted(cases)
u32(len(cases))
for case in cases:
    s = ''.join(map(chr, case))
    seq(s)
    for db in (unicodedata, old):
        bits = 0
        for bit, form in enumerate(forms):
            if db.is_normalized(form, s): bits |= 1 << bit
        u8(bits)
        for form in forms: seq(db.normalize(form, s))
with gzip.open('.cache/pyunicode-cpython-sequences.gz', 'wb', compresslevel=6) as f:
    f.write(out)
print(len(cases), main_size, len(out))
`

const repoCacheDir = "../../.cache"

func cachePath(name string) string { return filepath.Join(repoCacheDir, name) }

var fixtureOnce sync.Once
var fixtureData []byte
var fixtureErr error
var fixtureCases int

func ensureFixture(t testing.TB) []byte {
	t.Helper()
	fixtureOnce.Do(func() {
		if err := os.MkdirAll(repoCacheDir, 0o755); err != nil {
			fixtureErr = err
			return
		}
		cmd := cpytest.Command315(t, "-c", fixtureScript)
		cmd.Dir = "../.."
		out, err := cmd.CombinedOutput()
		if err != nil {
			fixtureErr = fmt.Errorf("CPython fixture generation: %v\n%s", err, out)
			return
		}
		fmt.Sscan(string(out), &fixtureCases)
		z, err := os.Open(cachePath("pyunicode-cpython.gz"))
		if err != nil {
			fixtureErr = err
			return
		}
		defer z.Close()
		r, err := gzip.NewReader(z)
		if err != nil {
			fixtureErr = err
			return
		}
		fixtureData, fixtureErr = io.ReadAll(r)
	})
	if fixtureErr != nil {
		t.Fatal(fixtureErr)
	}
	return fixtureData
}

type fixtureReader struct {
	data []byte
	pos  int
	t    *testing.T
}

func (r *fixtureReader) u8() int {
	if r.pos >= len(r.data) {
		r.t.Fatal("truncated fixture")
	}
	x := r.data[r.pos]
	r.pos++
	return int(x)
}

func (r *fixtureReader) u32() int {
	if r.pos+4 > len(r.data) {
		r.t.Fatal("truncated fixture")
	}
	x := int(r.data[r.pos]) | int(r.data[r.pos+1])<<8 | int(r.data[r.pos+2])<<16 | int(r.data[r.pos+3])<<24
	r.pos += 4
	return x
}

func (r *fixtureReader) f64() float64 {
	if r.pos+8 > len(r.data) {
		r.t.Fatal("truncated fixture")
	}
	x := uint64(r.data[r.pos]) | uint64(r.data[r.pos+1])<<8 | uint64(r.data[r.pos+2])<<16 | uint64(r.data[r.pos+3])<<24 |
		uint64(r.data[r.pos+4])<<32 | uint64(r.data[r.pos+5])<<40 | uint64(r.data[r.pos+6])<<48 | uint64(r.data[r.pos+7])<<56
	r.pos += 8
	return math.Float64frombits(x)
}

func (r *fixtureReader) cp24() rune {
	if r.pos+3 > len(r.data) {
		r.t.Fatal("truncated fixture")
	}
	x := rune(r.data[r.pos]) | rune(r.data[r.pos+1])<<8 | rune(r.data[r.pos+2])<<16
	r.pos += 3
	return x
}

func (r *fixtureReader) text() string {
	n := r.u8()
	if r.pos+n > len(r.data) {
		r.t.Fatal("truncated fixture")
	}
	s := string(r.data[r.pos : r.pos+n])
	r.pos += n
	return s
}

func (r *fixtureReader) seq() []rune {
	n := r.u8()
	out := make([]rune, n)
	for i := range out {
		out[i] = r.cp24()
	}
	return out
}

func (r *fixtureReader) seqtokRunes(base []rune) []rune {
	if r.u8() == 0 {
		return slices.Clone(base)
	}
	r.pos--
	return r.seq()
}

func (r *fixtureReader) seqtok(cp rune) []rune {
	return r.seqtokRunes([]rune{cp})
}

func fullMapping(cp rune, f func(rune, []rune) int) []rune {
	var buf [3]rune
	n := f(cp, buf[:])
	return slices.Clone(buf[:n])
}

func swapcase(cp rune) []rune {
	if _PyUnicode_IsUppercase(cp) {
		return fullMapping(cp, _PyUnicode_ToLowerFull)
	}
	if _PyUnicode_IsLowercase(cp) {
		return fullMapping(cp, _PyUnicode_ToUpperFull)
	}
	return []rune{cp}
}

func sigmaProbes(cp rune) [][]rune {
	return [][]rune{
		{'A', cp, '\u03a3'},
		{'1', cp, '\u03a3'},
		{'A', '\u03a3', cp},
		{'A', '\u03a3', cp, 'A'},
		{'A', '\u03a3', cp, '1'},
	}
}

func handleCapitalSigmaTest(input []rune, i int) rune {
	j := i - 1
	for ; j >= 0; j-- {
		if !_PyUnicode_IsCaseIgnorable(input[j]) {
			break
		}
	}
	finalSigma := j >= 0 && _PyUnicode_IsCased(input[j])
	if finalSigma {
		for j = i + 1; j < len(input); j++ {
			if !_PyUnicode_IsCaseIgnorable(input[j]) {
				break
			}
		}
		finalSigma = j == len(input) || !_PyUnicode_IsCased(input[j])
	}
	if finalSigma {
		return '\u03c2'
	}
	return '\u03c3'
}

func lowerSigmaProbe(input []rune) []rune {
	out := make([]rune, 0, len(input)+2)
	var mapped [3]rune
	for i, cp := range input {
		if cp == '\u03a3' {
			out = append(out, handleCapitalSigmaTest(input, i))
			continue
		}
		n := _PyUnicode_ToLowerFull(cp, mapped[:])
		out = append(out, mapped[:n]...)
	}
	return out
}

func titleCaseProbe(input []rune) []rune {
	out := make([]rune, 0, len(input)+2)
	var mapped [3]rune
	previousIsCased := false
	for i, cp := range input {
		var n int
		if previousIsCased {
			if cp == '\u03a3' {
				mapped[0] = handleCapitalSigmaTest(input, i)
				n = 1
			} else {
				n = _PyUnicode_ToLowerFull(cp, mapped[:])
			}
		} else {
			n = _PyUnicode_ToTitleFull(cp, mapped[:])
		}
		out = append(out, mapped[:n]...)
		previousIsCased = _PyUnicode_IsCased(cp)
	}
	return out
}

func TestExhaustiveCPython(t *testing.T) {
	r := &fixtureReader{data: ensureFixture(t), t: t}
	mismatch := 0
	check := func(ok bool, format string, args ...any) {
		if !ok && mismatch < 30 {
			t.Errorf(format, args...)
		}
		if !ok {
			mismatch++
		}
	}
	forms := []string{"NFC", "NFKC", "NFD", "NFKD"}
	for x := 0; x < 0x110000; x++ {
		cp := rune(x)
		flags := r.u32()
		wantBool := []bool{
			_PyUnicode_IsAlpha(cp), _PyUnicode_IsDecimalDigit(cp), _PyUnicode_IsDigit(cp),
			_PyUnicode_IsNumeric(cp), _PyUnicode_IsPrintable(cp), _PyUnicode_IsWhitespace(cp),
			_PyUnicode_IsLowercase(cp), _PyUnicode_IsUppercase(cp),
			_PyUnicode_IsTitlecase(cp) || _PyUnicode_IsUppercase(cp),
			_PyUnicode_IsXidStart(cp) || cp == '_',
			_PyUnicode_IsLinebreak(cp),
		}
		for bit, got := range wantBool {
			check((flags&(1<<bit) != 0) == got, "U+%04X predicate bit %d: got %v", x, bit, got)
		}

		gotMaps := [][]rune{
			fullMapping(cp, _PyUnicode_ToLowerFull), fullMapping(cp, _PyUnicode_ToUpperFull),
			fullMapping(cp, _PyUnicode_ToTitleFull), fullMapping(cp, _PyUnicode_ToFoldedFull),
			swapcase(cp), fullMapping(cp, _PyUnicode_ToTitleFull),
		}
		for i, got := range gotMaps {
			want := r.seqtok(cp)
			check(slices.Equal(got, want), "U+%04X mapping %d: got %U want %U", x, i, got, want)
		}
		for i, probe := range sigmaProbes(cp) {
			want := r.seqtokRunes(probe)
			got := lowerSigmaProbe(probe)
			check(slices.Equal(got, want), "U+%04X sigma probe %d: input %U got %U want %U", x, i, probe, got, want)
		}
		titleProbe := []rune{'a', cp, 'a'}
		wantTitle := r.seqtokRunes(titleProbe)
		gotTitle := titleCaseProbe(titleProbe)
		check(slices.Equal(gotTitle, wantTitle), "U+%04X title probe: input %U got %U want %U", x, titleProbe, gotTitle, wantTitle)

		for _, self := range []*UCD{nil, UCD_3_2_0} {
			check(unicodedata_UCD_category_impl(self, cp) == r.text(), "U+%04X category", x)
			check(unicodedata_UCD_bidirectional_impl(self, cp) == r.text(), "U+%04X bidirectional", x)
			check(unicodedata_UCD_combining_impl(self, cp) == r.u8(), "U+%04X combining", x)
			check(unicodedata_UCD_mirrored_impl(self, cp) == r.u8(), "U+%04X mirrored", x)
			check(unicodedata_UCD_east_asian_width_impl(self, cp) == r.text(), "U+%04X east asian width", x)
			check(unicodedata_UCD_decomposition_impl(self, cp) == r.text(), "U+%04X decomposition", x)
			decWant, digitWant := r.u8(), r.u8()
			dec, decOK := unicodedata_UCD_decimal_impl(self, cp)
			check((decOK && dec == decWant) || (!decOK && decWant == 255), "U+%04X decimal got %d,%v want %d", x, dec, decOK, decWant)
			digit, digitOK := unicodedata_UCD_digit_impl(self, cp)
			check((digitOK && digit == digitWant) || (!digitOK && digitWant == 255), "U+%04X digit got %d,%v want %d", x, digit, digitOK, digitWant)
			numericOKWant := r.u8() != 0
			numericWant := 0.0
			if numericOKWant {
				numericWant = r.f64()
			}
			numeric, numericOK := unicodedata_UCD_numeric_impl(self, cp)
			check(numericOK == numericOKWant && (!numericOK || numeric == numericWant), "U+%04X numeric got %v,%v want %v,%v", x, numeric, numericOK, numericWant, numericOKWant)
			name, nameOK := unicodedata_UCD_name_impl(self, cp)
			wantName := r.text()
			check((nameOK && name == wantName) || (!nameOK && wantName == ""), "U+%04X name got %q,%v want %q", x, name, nameOK, wantName)
		}

		for _, self := range []*UCD{nil, UCD_3_2_0} {
			bits := r.u8()
			for formIndex, form := range forms {
				wantSeq := r.seqtok(cp)
				gotSeq, err := unicodedata_UCD_normalize_impl(self, form, []rune{cp})
				check(err == nil && slices.Equal(gotSeq, wantSeq), "U+%04X normalize %s got %U want %U", x, form, gotSeq, wantSeq)
				gotNorm, err := unicodedata_UCD_is_normalized_impl(self, form, []rune{cp})
				wantNorm := bits&(1<<formIndex) != 0
				check(err == nil && gotNorm == wantNorm, "U+%04X is_normalized %s got %v want %v", x, form, gotNorm, wantNorm)
			}
		}
	}
	if mismatch != 0 {
		t.Fatalf("%d exhaustive mismatches", mismatch)
	}
	if r.pos != len(r.data) {
		t.Fatalf("fixture trailing bytes: pos %d len %d", r.pos, len(r.data))
	}
	t.Logf("compared %d code points exhaustively for ctype predicates/mappings, UCD properties and normalization", 0x110000)
}

func TestNormalizationSequencesCPython(t *testing.T) {
	ensureFixture(t)
	z, err := os.Open(cachePath("pyunicode-cpython-sequences.gz"))
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	gz, err := gzip.NewReader(z)
	if err != nil {
		t.Fatal(err)
	}
	seqData, err := io.ReadAll(gz)
	if err != nil {
		t.Fatal(err)
	}
	r := &fixtureReader{data: seqData, t: t}
	count := r.u32()
	forms := []string{"NFC", "NFKC", "NFD", "NFKD"}
	mismatch := 0
	for caseIndex := 0; caseIndex < count; caseIndex++ {
		input := r.seq()
		for _, self := range []*UCD{nil, UCD_3_2_0} {
			bits := r.u8()
			for formIndex, form := range forms {
				want := r.seq()
				got, err := unicodedata_UCD_normalize_impl(self, form, input)
				if err != nil || !slices.Equal(got, want) {
					mismatch++
					if mismatch < 20 {
						t.Errorf("case %d %s normalize: input %U got %U want %U", caseIndex, form, input, got, want)
					}
				}
				gotNorm, err := unicodedata_UCD_is_normalized_impl(self, form, input)
				wantNorm := bits&(1<<formIndex) != 0
				if err != nil || gotNorm != wantNorm {
					mismatch++
					if mismatch < 20 {
						t.Errorf("case %d %s is_normalized: input %U got %v want %v", caseIndex, form, input, gotNorm, wantNorm)
					}
				}
			}
		}
	}
	if mismatch != 0 {
		t.Fatalf("%d normalization sequence mismatches", mismatch)
	}
	t.Logf("compared %d sequence cases in four forms for two UCD versions", count)
}

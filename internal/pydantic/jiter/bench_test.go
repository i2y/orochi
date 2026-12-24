package jiter

import (
	"fmt"
	"math"
	"math/rand/v2"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Texts for the benchmarks and for TestLinear. The names are those of the
// crate's benchmarks where the texts are alike.
func numbers(n int, f func(r *rand.Rand) string) []byte {
	r := rand.New(rand.NewPCG(1, 2))
	parts := make([]string, n)
	for i := range parts {
		parts[i] = f(r)
	}
	return []byte("[" + strings.Join(parts, ", ") + "]")
}

func apiData(n int) []byte {
	return numbers(n, func(r *rand.Rand) string {
		i := r.IntN(1e6)
		return fmt.Sprintf(`{"id": %d, "name": "User %d", "email": "user%d@example.com", "active": %t, "score": %.2f, `+
			`"tags": ["alpha", "beta"], "address": {"street": "%d Main St", "city": "Springfield", "zip": null}, "created_at": "2024-05-%02dT12:34:56Z"}`,
			i, i, i, i%2 == 0, r.Float64()*100, i%1000, i%28+1)
	})
}

func BenchmarkParse(b *testing.B) {
	for _, c := range []struct {
		name string
		data []byte
	}{
		{"api", apiData(4000)},
		{"api_one", apiData(1)},
		{"doubles", numbers(50_000, func(r *rand.Rand) string { return strconv.FormatFloat(r.Float64()*1000, 'f', -1, 64) })},
		{"short_floats", numbers(50_000, func(r *rand.Rand) string { return strconv.FormatFloat(r.Float64()*1000, 'f', 2, 64) })},
		{"ints", numbers(50_000, func(r *rand.Rand) string { return strconv.Itoa(r.IntN(1e6)) })},
		{"bigints", numbers(10_000, func(r *rand.Rand) string { return strings.Repeat("7", 40+r.IntN(5)) })},
		{"strings", numbers(20_000, func(r *rand.Rand) string { return strconv.Quote(strings.Repeat("abcd ", r.IntN(20))) })},
		{"unicode", numbers(20_000, func(r *rand.Rand) string { return `"` + strings.Repeat("日本é ", r.IntN(20)) + `"` })},
		{"escapes", numbers(20_000, func(r *rand.Rand) string { return `"` + strings.Repeat(`a\n\u00e9`, r.IntN(10)) + `"` })},
		{"medium_response", readTestdata(b, "medium_response")},
		{"pass1", readTestdata(b, "pass1")},
		{"true_object", readTestdata(b, "true_object")},
	} {
		b.Run(c.name, func(b *testing.B) {
			b.SetBytes(int64(len(c.data)))
			b.ReportAllocs()
			for b.Loop() {
				if _, err := Parse(c.data, Config{}); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// growth returns how many times as long large takes as small, at best. When that
// is more than most, it measures again, for a minute: a machine that does
// something else in between makes some of the times longer, but not all.
func growth(most float64, small, large func()) float64 {
	took := func(f func()) time.Duration {
		start := time.Now()
		f()
		return time.Since(start)
	}
	best := math.Inf(1)
	for end := time.Now().Add(time.Minute); ; {
		// The shorter of two: one that is stopped would hide the growth.
		one := took(small)
		best = min(best, float64(took(large))/float64(max(min(one, took(small)), 100*time.Microsecond)))
		if best <= most || time.Now().After(end) {
			return best
		}
	}
}

// TestLinear checks that ten times the text takes about ten times as long for
// texts that are made to be slow.
func TestLinear(t *testing.T) {
	for _, c := range []struct {
		name string
		text func(n int) string
	}{
		{"escapes", func(n int) string { return `"` + strings.Repeat(`\u00e9\n`, n/8) + `"` }},
		{"strings with one escape", func(n int) string { return "[" + strings.Repeat(`"\n",`, n/5) + "0]" }},
		{"unclosed string", func(n int) string { return `"` + strings.Repeat("é", n/2) }},
		{"invalid at the end", func(n int) string { return `"` + strings.Repeat("é", n/2) + "\xff\"" }},
		{"deep", func(n int) string {
			one := strings.Repeat("[", 199) + "1" + strings.Repeat("]", 199)
			return "[" + strings.Repeat(one+",", n/400) + "0]"
		}},
		{"fraction", func(n int) string { return "0." + strings.Repeat("7", n) }},
		{"zeros and exponent", func(n int) string { return "0." + strings.Repeat("0", n) + "1e" + strconv.Itoa(n) }},
		{"exponent", func(n int) string { return "1e" + strings.Repeat("9", n) }},
		{"long ints", func(n int) string { return "[" + strings.Repeat(strings.Repeat("9", 4300)+",", n/4300) + "0]" }},
		{"lines", func(n int) string { return strings.Repeat("\n", n) + "x" }},
	} {
		parse := func(n int) func() {
			data := []byte(c.text(n))
			return func() {
				if _, err := Parse(data, Config{}); err != nil {
					_ = err.Description(data)
				}
			}
		}
		if times := growth(40, parse(200_000), parse(2_000_000)); times > 40 {
			t.Errorf("%s: 2 MB take %.0f times as long as 200 KB", c.name, times)
		}
	}
}

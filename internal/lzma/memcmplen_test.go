package lzma

import (
	"math/rand"
	"testing"
)

func TestMemcmplenWordAtATime(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	b := make([]byte, 10000)
	r.Read(b)
	for i := 0; i < 100000; i++ {
		p1 := r.Intn(9000)
		p2 := r.Intn(9000)
		length := uint32(r.Intn(100))
		limit := length + uint32(r.Intn(900))
		if p1+int(limit)+8 >= len(b) || p2+int(limit)+8 >= len(b) {
			continue
		}
		got := memcmplen(b, p1, p2, length, limit)
		want := length
		for want < limit && b[p1+int(want)] == b[p2+int(want)] {
			want++
		}
		if got != want {
			t.Fatalf("i%d p%d,%d len%d limit%d got%d want%d bytes%x%x", i, p1, p2, length, limit, got, want, b[p1+int(want):p1+int(want)+4], b[p2+int(want):p2+int(want)+4])
		}
	}
}

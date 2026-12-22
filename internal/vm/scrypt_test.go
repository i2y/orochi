package vm

import (
	"encoding/hex"
	"fmt"
	"testing"
)

// TestScryptRFC7914 checks scryptKey against the test vectors of RFC 7914
// section 12.
func TestScryptRFC7914(t *testing.T) {
	vectors := []struct {
		password, salt string
		N, r, p, dkLen int
		want           string
		big            bool
	}{
		{"", "", 16, 1, 1, 64,
			"77d6576238657b203b19ca42c18a0497f16b4844e3074ae8dfdffa3fede21442" +
				"fcd0069ded0948f8326a753a0fc81f17e8d3e0fb2e0d3628cf35e20c38d18906", false},
		{"password", "NaCl", 1024, 8, 16, 64,
			"fdbabe1c9d3472007856e7190d01e9fe7c6ad7cbc8237830e77376634b373162" +
				"2eaf30d92e22a3886ff109279d9830dac727afb94a83ee6d8360cbdfa2cc0640", false},
		{"pleaseletmein", "SodiumChloride", 16384, 8, 1, 64,
			"7023bdcb3afd7348461c06cd81fd38ebfda8fbba904f8e3ea9b543f6545da1f2" +
				"d5432955613f0fcf62d49705242a9af9e61e85dc0d651e40dfcf017b45575887", false},
		{"pleaseletmein", "SodiumChloride", 1048576, 8, 1, 64,
			"2101cb9b6a511aaeaddbbe09cf70f881ec568d574a2ffd4dabe5ee9820adaa47" +
				"8e56fd8f4ba5d09ffa1c6d927c40f4c337304049e8a952fbcbf45c6fa77a41a4", true},
	}
	for _, v := range vectors {
		if v.big && testing.Short() {
			continue // 1 GiB of memory
		}
		name := fmt.Sprintf("N=%d_r=%d_p=%d", v.N, v.r, v.p)
		t.Run(name, func(t *testing.T) {
			got, err := scryptKey([]byte(v.password), []byte(v.salt), v.N, v.r, v.p, v.dkLen, nil)
			if err != nil {
				t.Fatal(err)
			}
			if hex.EncodeToString(got) != v.want {
				t.Errorf("got %x, want %s", got, v.want)
			}
		})
	}
}

// TestScryptKeyLengths checks that a shorter key is the prefix of a longer
// one (PBKDF2 with one iteration is a stream of blocks) and a very short one.
func TestScryptKeyLengths(t *testing.T) {
	long, err := scryptKey([]byte("pw"), []byte("salt"), 16, 2, 2, 100, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []int{1, 31, 32, 33, 64, 99} {
		short, err := scryptKey([]byte("pw"), []byte("salt"), 16, 2, 2, n, nil)
		if err != nil {
			t.Fatal(err)
		}
		if string(short) != string(long[:n]) {
			t.Errorf("dklen %d: %x is not a prefix of %x", n, short, long)
		}
	}
}

// TestScryptCheck checks the parameter validation against what OpenSSL 3
// reports (the reasons that CPython's _hashlib.scrypt shows).
func TestScryptCheck(t *testing.T) {
	const (
		mem     = "memory limit exceeded"
		toolong = "parameter too large"
	)
	for _, c := range []struct {
		N, r, p, maxmem uint64
		want            string
	}{
		{2, 0, 1, 0, scryptInvalid},
		{2, 1, 0, 0, scryptInvalid},
		{2, 1, 1, 0, ""},
		{1 << 32, 1, 1, 0, mem},
		{2, 1 << 32, 1, 0, toolong},
		{2, 1<<32 - 1, 1, 0, mem},
		{2, 1, 1 << 32, 1, toolong},
		{2, 1, 1 << 30, 0, mem},
		{16384, 8, 1, 0, ""},
		{16384, 8, 1, 16 * 1024 * 1024, mem},
		{16384, 8, 1, 1 << 30, ""},
		{32768, 8, 1, 0, mem},
		{32768, 1, 1, 0, ""},
		{65536, 1, 1, 0, mem},
		{2, 65536, 1, 0, mem},
		{2, 32768, 1, 0, ""},
		{1 << 62, 1, 1, 1<<31 - 1, mem},
	} {
		if got := scryptCheck(c.N, c.r, c.p, c.maxmem); got != c.want {
			t.Errorf("scryptCheck(%d, %d, %d, %d) = %q, want %q", c.N, c.r, c.p, c.maxmem, got, c.want)
		}
	}
}

func BenchmarkScrypt(b *testing.B) {
	for i := 0; i < b.N; i++ {
		scryptKey([]byte("password"), []byte("NaCl"), 16384, 8, 1, 64, nil)
	}
}

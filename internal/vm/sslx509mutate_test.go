//go:build !orochi_nossl

package vm

import (
	"encoding/hex"
	"encoding/pem"
	"math/rand"
	"os"
	"path/filepath"
	"testing"
)

func sslSeedBlocks(typ string) [][]byte {
	var out [][]byte
	files, _ := filepath.Glob(filepath.Join(sslTestCertbase, "*"))
	for _, p := range files {
		data, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		for {
			var b *pem.Block
			b, data = pem.Decode(data)
			if b == nil {
				break
			}
			if b.Type == typ {
				out = append(out, b.Bytes)
			}
		}
	}
	return out
}

func sslMutate(r *rand.Rand, in []byte) []byte {
	b := append([]byte(nil), in...)
	for n := 1 + r.Intn(4); n > 0 && len(b) > 0; n-- {
		i := r.Intn(len(b))
		switch r.Intn(6) {
		case 0:
			b[i] ^= byte(1 << r.Intn(8))
		case 1:
			b[i] = byte(r.Intn(256))
		case 2:
			b = append(b[:i:i], append([]byte{byte(r.Intn(256))}, b[i:]...)...)
		case 3:
			j := i + r.Intn(len(b)-i)
			b = append(b[:i:i], b[j:]...)
		case 4:
			b = b[:i]
		case 5:
			b[i] = []byte{0x80, 0x81, 0x82, 0x84, 0x88, 0xff, 0x00, 0x7f}[r.Intn(8)]
		}
	}
	return b
}

// TestSSLDecodersMutatedInputs gives the certificate and CRL decoders
// mutations of CPython's test certificates (flipped and replaced octets,
// inserted and cut ones, extreme length octets) and checks that none
// panics: a peer's certificate is decoded during the handshake.
func TestSSLDecodersMutatedInputs(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	certs := sslSeedBlocks("CERTIFICATE")
	crls := sslSeedBlocks("X509 CRL")
	iters := 0
	run := func(kind string, in []byte, f func([]byte)) {
		defer func() {
			if e := recover(); e != nil {
				t.Fatalf("%s panics: %v\ninput %s", kind, e, hex.EncodeToString(in))
			}
		}()
		f(in)
	}
	for round := 0; round < 3000; round++ {
		for _, c := range certs {
			in := sslMutate(r, c)
			iters++
			run("d2i_X509", in, func(b []byte) {
				x, _, err := sslD2iX509(b)
				if err == nil && x != nil {
					var peer string
					sslX509CheckHost(x, "www.example.com", len("www.example.com"), 0, &peer)
					sslX509CheckIP(x, []byte{127, 0, 0, 1}, 0)
				}
			})
		}
		for _, c := range crls {
			in := sslMutate(r, c)
			iters++
			run("d2i_X509_CRL", in, func(b []byte) { sslD2iX509CRL(b) })
		}
	}
	t.Logf("%d inputs, %d cert seeds, %d CRL seeds", iters, len(certs), len(crls))
}

// orochi: fast CRC evaluation for the bzip2 decoder. The CRC update is
// exactly C's BZ_UPDATE_CRC semantics — the same value results — but the
// bytes are processed eight at a time with slicing tables instead of one
// at a time. crc32TableSlicing[i] is derived from BZ2_crc32Table: the
// effect of one byte followed by i zero bytes.

package bzip2

import "sync"

var crc32Slicing [8][256]uint32
var makeCRC32Slicing = sync.OnceFunc(initCRC32Slicing)

func initCRC32Slicing() {
	for x := 0; x < 256; x++ {
		crc32Slicing[0][x] = BZ2_crc32Table[x]
	}
	for i := 1; i < 8; i++ {
		for x := 0; x < 256; x++ {
			c := crc32Slicing[i-1][x]
			crc32Slicing[i][x] = (c << 8) ^ BZ2_crc32Table[c>>24]
		}
	}
}

// crc32Fast is exactly the iterated bzUpdateCRC of the bytes of b onto
// crc, evaluated eight bytes at a time.
func crc32Fast(crc uint32, b []byte) uint32 {
	makeCRC32Slicing()
	t := &crc32Slicing
	for len(b) >= 8 {
		crc = t[7][(crc>>24)^uint32(b[0])] ^
			t[6][((crc>>16)&0xff)^uint32(b[1])] ^
			t[5][((crc>>8)&0xff)^uint32(b[2])] ^
			t[4][(crc&0xff)^uint32(b[3])] ^
			t[3][b[4]] ^
			t[2][b[5]] ^
			t[1][b[6]] ^
			t[0][b[7]]
		b = b[8:]
	}
	for _, c := range b {
		crc = (crc << 8) ^ BZ2_crc32Table[(crc>>24)^uint32(c)]
	}
	return crc
}

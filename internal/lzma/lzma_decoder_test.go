package lzma

import (
	"bytes"
	"encoding/hex"
	"testing"
)

func mustHex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func testPayload() []byte {
	base := append([]byte("hello world hello hello hello"), bytes.Repeat([]byte{0}, 0)...)
	for i := 0; i < 256; i++ {
		base = append(base, byte(i))
	}
	return bytes.Repeat(base, 4)
}

func rawDecode(t *testing.T, filters []Filter, compressed []byte, outSize int) ([]byte, Ret, int) {
	t.Helper()
	var s Stream
	if ret := RawDecoder(&s, filters); ret != OK {
		t.Fatalf("RawDecoder: %v", ret)
	}
	out := make([]byte, outSize)
	s.In = compressed
	s.Out = out
	ret := s.Code(Finish)
	return out, ret, len(s.In)
}

func TestRawLZMA1DecodeCPythonSample(t *testing.T) {
	compressed := mustHex(t, "00341949ee8de917893a335ffd80894409a7308e2928e66f45b0135b6a3a0e167447c031362236294104862d6077c7d6694e67dde86ce1a628fdde65b8264174de319df6874d833422f65e8d85a70c51d2ea3e73ef2bf1ae40e948c41fdbdc94ca9134a6c9e696fa795fc726431d179ee5326dbd32317c81717d4ad6c063b5fccb4abb67fb439ad09299217a141c0ab19f89b136d33ddb1dfe0a4636ff575dd875f48f8d20314bfb8ada6c3f9fb90e8e09564c46030b63fb681c5c79e92adbc537cd20165d499394ef750a31bca231f00010ac9ab6957e1c7bd6d3461c482b75cca88fa2f9dd1a076fa11a2af52894132d8ff4092acf44a3baf7e5a9ea624fa02b57ffffa0d3c000")
	want := testPayload()
	out, ret, left := rawDecode(t, []Filter{{ID: FilterLZMA1, Options: &OptionsLZMA{DictSize: 1 << 20, LC: 3, LP: 0, PB: 2}}}, compressed, len(want))
	if ret != StreamEnd || left != 0 || !bytes.Equal(out, want) {
		t.Fatalf("ret=%v left=%d equal=%v outlen=%d", ret, left, bytes.Equal(out, want), len(out))
	}
}

func TestRawLZMA2DecodeCPythonSample(t *testing.T) {
	compressed := mustHex(t, "e0047301015d00341949ee8de917893a335ffd80894409a7308e2928e66f45b0135b6a3a0e167447c031362236294104862d6077c7d6694e67dde86ce1a628fdde65b8264174de319df6874d833422f65e8d85a70c51d2ea3e73ef2bf1ae40e948c41fdbdc94ca9134a6c9e696fa795fc726431d179ee5326dbd32317c81717d4ad6c063b5fccb4abb67fb439ad09299217a141c0ab19f89b136d33ddb1dfe0a4636ff575dd875f48f8d20314bfb8ada6c3f9fb90e8e09564c46030b63fb681c5c79e92adbc537cd20165d499394ef750a31bca231f00010ac9ab6957e1c7bd6d3461c482b75cca88fa2f9dd1a076fa11a2af52894132d8ff4092acf44a3baf7e5a9ea624ec87a0000")
	want := testPayload()
	out, ret, left := rawDecode(t, []Filter{{ID: FilterLZMA2, Options: &OptionsLZMA{DictSize: 1 << 20}}}, compressed, len(want))
	if ret != StreamEnd || left != 0 || !bytes.Equal(out, want) {
		t.Fatalf("ret=%v left=%d equal=%v outlen=%d", ret, left, bytes.Equal(out, want), len(out))
	}
}

func TestStreamDecodeCPythonSampleCRC64(t *testing.T) {
	compressed := mustHex(t, "fd377a585a000004e6d6b4460200210116000000742fe5a3e0047301015d00341949ee8de917893a335ffd80894409a7308e2928e66f45b0135b6a3a0e167447c031362236294104862d6077c7d6694e67dde86ce1a628fdde65b8264174de319df6874d833422f65e8d85a70c51d2ea3e73ef2bf1ae40e948c41fdbdc94ca9134a6c9e696fa795fc726431d179ee5326dbd32317c81717d4ad6c063b5fccb4abb67fb439ad09299217a141c0ab19f89b136d33ddb1dfe0a4636ff575dd875f48f8d20314bfb8ada6c3f9fb90e8e09564c46030b63fb681c5c79e92adbc537cd20165d499394ef750a31bca231f00010ac9ab6957e1c7bd6d3461c482b75cca88fa2f9dd1a076fa11a2af52894132d8ff4092acf44a3baf7e5a9ea624ec87a000000000006ecc9c64ae67d0200019d02f408000068527a1fb1c467fb020000000004595a")
	want := testPayload()
	var s Stream
	if ret := StreamDecoder(&s, 1<<30, Concatenated); ret != OK {
		t.Fatalf("StreamDecoder: %v", ret)
	}
	out := make([]byte, len(want))
	s.In = compressed
	s.Out = out
	ret := s.Code(Finish)
	if ret != StreamEnd || len(s.In) != 0 || !bytes.Equal(out, want) {
		t.Fatalf("ret=%v left=%d equal=%v totalout=%d", ret, len(s.In), bytes.Equal(out, want), s.TotalOut)
	}
	if got := s.GetCheck(); got != CheckCRC64 {
		t.Fatalf("check %v", got)
	}
}

const cpythonAloneSampleHex = "5d00008000ffffffffffffffff00341949ee8de917893a335ffd80894409a7308e2928e66f45b0135b6a3a0e167447c031362236294104862d6077c7d6694e67dde86ce1a628fdde65b8264174de319df6874d833422f65e8d85a70c51d2ea3e73ef2bf1ae40e948c41fdbdc94ca9134a6c9e696fa795fc726431d179ee5326dbd32317c81717d4ad6c063b5fccb4abb67fb439ad09299217a141c0ab19f89b136d33ddb1dfe0a4636ff575dd875f48f8d20314bfb8ada6c3f9fb90e8e09564c46030b63fb681c5c79e92adbc537cd20165d499394ef750a31bca231f00010ac9ab6957e1c7bd6d3461c482b75cca88fa2f9dd1a076fa11a2af52894132d8ff4092acf44a3baf7e5a9ea624fa02b57ffffa0d3c000"

func TestAloneDecodeCPythonSample(t *testing.T) {
	compressed := mustHex(t, cpythonAloneSampleHex)
	want := testPayload()
	var s Stream
	if ret := AloneDecoder(&s, 1<<30); ret != OK {
		t.Fatalf("AloneDecoder: %v", ret)
	}
	out := make([]byte, len(want))
	s.In = compressed
	s.Out = out
	ret := s.Code(Finish)
	if ret != StreamEnd || len(s.In) != 0 || !bytes.Equal(out, want) {
		t.Fatalf("ret=%v left=%d equal=%v totalout=%d", ret, len(s.In), bytes.Equal(out, want), s.TotalOut)
	}
}

func TestAutoDecodeCPythonAloneSample(t *testing.T) {
	compressed := mustHex(t, cpythonAloneSampleHex)
	want := testPayload()
	var s Stream
	if ret := AutoDecoder(&s, 1<<30, Concatenated); ret != OK {
		t.Fatalf("AutoDecoder: %v", ret)
	}
	out := make([]byte, len(want))
	s.In = compressed
	s.Out = out
	ret := s.Code(Finish)
	if ret != StreamEnd || len(s.In) != 0 || !bytes.Equal(out, want) {
		t.Fatalf("ret=%v left=%d equal=%v totalout=%d", ret, len(s.In), bytes.Equal(out, want), s.TotalOut)
	}
}

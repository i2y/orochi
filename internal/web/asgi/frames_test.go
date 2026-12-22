package asgi

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"
	"testing/iotest"
)

// The examples of RFC 6455, 1.3 and 5.7.

func TestAcceptKey(t *testing.T) {
	if got := acceptKey([]string{"dGhlIHNhbXBsZSBub25jZQ=="}); got != "s3pPLMBiTxaQ9kYGzzhZRbK+xOo=" {
		t.Errorf("got %q", got)
	}
	for _, keys := range [][]string{nil, {""}, {"x"}, {"dGhlIHNhbXBsZSBub25jZQ"}, {"dGhlIHNhbXBsZQ=="}, {"dGhlIHNhbXBsZSBub25jZQ==", "dGhlIHNhbXBsZSBub25jZQ=="}} {
		if got := acceptKey(keys); got != "" {
			t.Errorf("%q: got %q", keys, got)
		}
	}
}

func TestFrameHeader(t *testing.T) {
	for _, c := range []struct {
		op   byte
		size int
		want string
	}{
		{opText, 5, "\x81\x05"},
		{opPing, 5, "\x89\x05"},
		{opBinary, 125, "\x82\x7d"},
		{opBinary, 126, "\x82\x7e\x00\x7e"},
		{opBinary, 256, "\x82\x7e\x01\x00"},
		{opBinary, 65535, "\x82\x7e\xff\xff"},
		{opBinary, 65536, "\x82\x7f\x00\x00\x00\x00\x00\x01\x00\x00"},
	} {
		if got := string(appendFrameHeader(nil, c.op, c.size)); got != c.want {
			t.Errorf("%d bytes: got %q, want %q", c.size, got, c.want)
		}
	}
}

const (
	maskedHello = "\x85\x37\xfa\x21\x3d\x7f\x9f\x4d\x51\x58"
	noMask      = "\x00\x00\x00\x00"
)

func TestFrameReader(t *testing.T) {
	long := strings.Repeat("0123456789", 2000)
	for name, c := range map[string]struct{ in, want string }{
		"text":       {"\x81" + maskedHello, "1 Hello."},
		"pong":       {"\x8a" + maskedHello, "a Hello."},
		"fragments":  {"\x01\x83" + noMask + "Hel\x80\x82" + noMask + "lo", "1 Hello."},
		"ping":       {"\x02\x80" + noMask + "\x89\x81" + noMask + "p\x00\x80" + noMask + "\x80\x81" + noMask + "x", "9 p.2 x."},
		"empty":      {"\x81\x80" + noMask + "\x82\x80" + noMask, "1 .2 ."},
		"two":        {"\x81" + maskedHello + "\x82" + maskedHello, "1 Hello.2 Hello."},
		"split char": {"\x01\x81" + noMask + "\xc3\x80\x81" + noMask + "\xa9", "1 \xc3\xa9."},
		"16 bits":    {"\x82\xfe\x4e\x20" + noMask + long, "2 " + long + "."},
		"64 bits":    {"\x82\xff\x00\x00\x00\x00\x00\x00\x4e\x20" + noMask + long, "2 " + long + "."},
		"long form":  {"\x82\xff\x00\x00\x00\x00\x00\x00\x00\x01" + noMask + "x", "2 x."},

		"reserved bit":         {"\xc1" + maskedHello, "1002 a reserved bit is set"},
		"opcode 3":             {"\x83" + maskedHello, "1002 an unknown opcode"},
		"opcode b":             {"\x8b" + maskedHello, "1002 an unknown opcode"},
		"no mask":              {"\x81\x05Hello", "1002 a frame of the client is not masked"},
		"continuation":         {"\x80" + maskedHello, "1002 a continuation without a message"},
		"message in a message": {"\x01" + maskedHello + "\x81" + maskedHello, "1002 a message before the end of the last one"},
		"ping in fragments":    {"\x09" + maskedHello, "1002 a control frame is fragmented or too long"},
		"long ping":            {"\x89\xfe\x00\x7e" + noMask, "1002 a control frame is fragmented or too long"},
		"negative":             {"\x82\xff\x80\x00\x00\x00\x00\x00\x00\x01" + noMask, "1002 the length of a frame has its first bit set"},
		"not utf-8":            {"\x81\x81" + noMask + "\xff", "1007 a text message is not UTF-8"},
		"half a char":          {"\x81\x81" + noMask + "\xc3", "1007 a text message is not UTF-8"},
		"surrogate":            {"\x81\x83" + noMask + "\xed\xa0\x80", "1007 a text message is not UTF-8"},
		"large":                {"\x82\xff\x00\x00\x00\x00\x7f\xff\xff\xff" + noMask, "1009 the message is too large"},
		"large in fragments":   {"\x02\xfe\x4e\x20" + noMask + long + "\x80\x81" + noMask, "1009 the message is too large"},
		"cut off":              {"\x82\xff\x00\x00\x00\x00\x00\x00\x4e\x20" + noMask + "abc", "unexpected EOF"},
		"cut off header":       {"\x82", "unexpected EOF"},
	} {
		for _, small := range []bool{false, true} {
			var r io.Reader = strings.NewReader(c.in)
			if small {
				r = iotest.OneByteReader(r)
			}
			f := &frameReader{r: bufio.NewReader(r), max: 20000}
			var got strings.Builder
			for {
				op, data, err := f.next()
				if err == io.EOF {
					break
				}
				var fail *closeError
				if errors.As(err, &fail) {
					got.Reset()
					got.WriteString(string(rune('0'+fail.code/1000)) + "00" + string(rune('0'+fail.code%10)) + " " + fail.reason)
					break
				}
				if err != nil {
					got.WriteString(err.Error())
					break
				}
				got.WriteByte("0123456789abcdef"[op])
				got.WriteString(" " + string(data) + ".")
			}
			if got.String() != c.want {
				t.Errorf("%s: got %.100q, want %.100q", name, got.String(), c.want)
			}
		}
	}
}

func TestUnmask(t *testing.T) {
	key := [4]byte{1, 2, 4, 8}
	for size := range 40 {
		for pos := range 4 {
			got := bytes.Repeat([]byte{0xf0}, size)
			unmask(got, key, pos)
			for i, b := range got {
				if b != 0xf0^key[(pos+i)%4] {
					t.Fatalf("%d bytes from %d: byte %d is %x", size, pos, i, b)
				}
			}
		}
	}
}

func TestClosePayload(t *testing.T) {
	for _, c := range []struct {
		code   int
		reason string
		want   string
	}{
		{1000, "", "\x03\xe8"},
		{4999, "bye", "\x13\x87bye"},
		{closeNoStatus, "", ""},
		{1000, strings.Repeat("a", 123), "\x03\xe8" + strings.Repeat("a", 123)},
		{1000, strings.Repeat("a", 121) + "\u3042b", "\x03\xe8" + strings.Repeat("a", 121)},
		{1000, strings.Repeat("a", 120) + "\u3042b", "\x03\xe8" + strings.Repeat("a", 120) + "\u3042"},
	} {
		if got := string(closePayload(c.code, c.reason)); got != c.want {
			t.Errorf("%d %q: got %q", c.code, c.reason, got)
		}
	}
}

package cryptography

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
)

// pemBlock is a block of a PEM text.
type pemBlock struct {
	tag     string
	headers []string
	data    []byte
}

func (b *pemBlock) header(name string) (string, bool) {
	for _, h := range b.headers {
		if key, value, ok := strings.Cut(h, ":"); ok && strings.TrimSpace(key) == name {
			return strings.TrimSpace(value), true
		}
	}
	return "", false
}

const (
	pemBegin = "-----BEGIN "
	pemEnd   = "-----END "
	pemDash  = "-----"
)

var errPEMFraming = errors.New("MalformedFraming")

// findPEM returns the first block whose tag want takes, or nil when there are
// blocks but none of these. The blocks before it must be well formed. Unlike
// encoding/pem it does not skip a malformed block: a caller that means the
// first key would get the second one.
func findPEM(text []byte, want func(tag string) bool) (*pemBlock, error) {
	found := false
	for {
		b, rest, err := nextPEM(text)
		if err != nil {
			return nil, err
		}
		if b == nil {
			if !found {
				return nil, errPEMFraming
			}
			return nil, nil
		}
		if want(b.tag) {
			return b, nil
		}
		found, text = true, rest
	}
}

func nextPEM(text []byte) (b *pemBlock, rest []byte, err error) {
	_, text, ok := bytes.Cut(text, []byte(pemBegin))
	if !ok {
		return nil, nil, nil
	}
	tag, text, ok := bytes.Cut(text, []byte(pemDash))
	if !ok {
		return nil, nil, errPEMFraming
	}
	body, text, ok := bytes.Cut(text, []byte(pemEnd))
	if !ok {
		return nil, nil, errPEMFraming
	}
	end, text, ok := bytes.Cut(text, []byte(pemDash))
	if !ok {
		return nil, nil, errPEMFraming
	}
	if !bytes.Equal(tag, end) {
		return nil, nil, fmt.Errorf("MismatchedTags(%q, %q)", tag, end)
	}
	b = &pemBlock{tag: string(tag)}
	lines := strings.Split(string(body), "\n")
	data := make([]byte, 0, len(body))
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if strings.Contains(line, ":") && len(data) == 0 {
			b.headers = append(b.headers, line)
			continue
		}
		data = append(data, strings.Join(strings.Fields(line), "")...)
	}
	b.data = make([]byte, base64.StdEncoding.DecodedLen(len(data)))
	n, err := base64.StdEncoding.Strict().Decode(b.data, data)
	if err != nil {
		var at base64.CorruptInputError
		if errors.As(err, &at) && int(at) < len(data) {
			return nil, nil, fmt.Errorf("InvalidData(InvalidByte(%d, %d))", int(at), data[at])
		}
		return nil, nil, errors.New("InvalidData(InvalidLength)")
	}
	b.data = b.data[:n]
	return b, text, nil
}

// writePEM encodes data in lines of 64 characters.
func writePEM(tag, headers string, data []byte) []byte {
	var out bytes.Buffer
	out.WriteString(pemBegin + tag + pemDash + "\n" + headers)
	text := base64.StdEncoding.EncodeToString(data)
	for len(text) > 0 {
		n := min(len(text), 64)
		out.WriteString(text[:n] + "\n")
		text = text[n:]
	}
	out.WriteString(pemEnd + tag + pemDash + "\n")
	return out.Bytes()
}

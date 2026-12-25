//go:build !orochi_nossl

// This file is a translation to Go, with changes, of parts of these files of
// OpenSSL 3.6:
//   crypto/x509/x509_lu.c
//     Copyright 1995-2026 The OpenSSL Project Authors. All Rights Reserved.
//   crypto/x509/by_file.c
//     Copyright 1995-2025 The OpenSSL Project Authors. All Rights Reserved.
//   crypto/x509/by_dir.c
//     Copyright 1995-2026 The OpenSSL Project Authors. All Rights Reserved.
//   crypto/x509/x509_d2.c
//   crypto/pem/pem_lib.c
//   crypto/pem/pem_info.c
//   crypto/evp/encode.c
//   crypto/asn1/a_d2i_fp.c
//     Copyright The OpenSSL Project Authors
// Licensed under the Apache License 2.0; its text is in section 3.9 of
// THIRD_PARTY_NOTICES.md.

// A port of OpenSSL 3.6's certificate store and its loaders, for _ssl's
// load_verify_locations, set_default_verify_paths, get_ca_certs and
// cert_store_stats and for the verifier (sslx509vfy.go):
//   - crypto/x509/x509_lu.c: the X509_OBJECT stack of an X509_STORE
//     (x509_object_cmp, x509_store_add, X509_STORE_add_cert,
//     X509_STORE_add_crl, X509_OBJECT_retrieve_match, x509_object_idx_cnt,
//     X509_OBJECT_retrieve_by_subject, ossl_x509_store_ctx_get_by_subject,
//     X509_STORE_CTX_get1_certs and X509_STORE_CTX_get1_crls);
//   - crypto/x509/by_file.c: X509_load_cert_file_ex, X509_load_crl_file and
//     X509_load_cert_crl_file_ex, and the default file of by_file_ctrl_ex;
//   - crypto/x509/by_dir.c: add_cert_dir, get_cert_by_subject_ex and the
//     default directory of dir_ctrl;
//   - crypto/x509/x509_d2.c: X509_STORE_set_default_paths_ex;
//   - crypto/pem/pem_lib.c and pem_info.c: PEM_read_bio_ex (get_name,
//     get_header_and_data, sanitize_line), PEM_bytes_read_bio (check_pem),
//     PEM_get_EVP_CIPHER_INFO and PEM_X509_INFO_read_bio_ex;
//   - crypto/evp/encode.c: EVP_DecodeUpdate and EVP_DecodeFinal;
//   - crypto/asn1/a_d2i_fp.c: asn1_d2i_read_bio, as d2i_X509_bio reads one
//     DER object;
//   - Modules/_ssl.c of CPython: _add_ca_certs.
// Errors are kept as OpenSSL's error queue keeps them, as far as _ssl looks
// at them: the library, reason code, reason name and text of the last one.
//
// orochi: how this differs from OpenSSL:
//   - The store sorts its objects with a stable sort. OpenSSL sorts with
//     the C library's qsort, which is not stable for seven or more objects
//     on macOS (and on glibc 2.37 and 2.38); there two certificates with
//     the same subject can end up in either order, which changes the order
//     get_ca_certs() returns them in and which one is tried first as an
//     issuer.
//   - X509_STORE_set_default_paths_ex also adds an X509_LOOKUP_store,
//     with no URI (X509_LOOKUP_add_store_ex with NULL, which OpenSSL 3.6
//     ignores), so that it finds nothing; it is not ported.
//   - The default certificate file and directory are those of a Homebrew
//     OpenSSL 3 on macOS and of the distribution's bundle on Linux, chosen
//     when the module needs them (sslOpenSSLDefaultPaths).
//   - Encrypted PEM blocks (Proc-Type: 4,ENCRYPTED with a DEK-Info that
//     PEM_get_EVP_CIPHER_INFO accepts) are refused as if the pass phrase
//     were wrong (PEM_R_BAD_DECRYPT): no cipher of PEM's legacy encryption
//     is ported. OpenSSL with no password callback asks for one on the
//     terminal.
//   - d2i_X509 failures are reported as ERR_R_NESTED_ASN1_ERROR, or
//     ASN1_R_FIELD_MISSING for an empty SEQUENCE, the errors OpenSSL's
//     template decoder leaves last for the common malformed inputs; other
//     inputs may leave a different ASN1 reason in OpenSSL.
//   - Private keys in a CA file are checked with Go's parsers (PKCS#8,
//     PKCS#1 and SEC 1), which do not take every key OpenSSL decodes.

package vm

import (
	"bufio"
	"bytes"
	"crypto/x509"
	"io"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// sslOSSLErr is an entry of OpenSSL's error queue as _ssl reports it:
// library name, ERR_GET_REASON of the code, the reason name CPython's
// table knows ("" for none) and ERR_reason_error_string.
type sslOSSLErr struct {
	lib    string
	reason int
	name   string
	text   string
}

func (e *sslOSSLErr) Error() string { return e.text }

const sslErrRFlagCommon = 1 << 19

var (
	errPEMNoStartLine    = &sslOSSLErr{"PEM", 108, "NO_START_LINE", "no start line"}
	errPEMBadEndLine     = &sslOSSLErr{"PEM", 102, "BAD_END_LINE", "bad end line"}
	errPEMBadBase64      = &sslOSSLErr{"PEM", 100, "BAD_BASE64_DECODE", "bad base64 decode"}
	errPEMNotProcType    = &sslOSSLErr{"PEM", 107, "NOT_PROC_TYPE", "not proc type"}
	errPEMNotEncrypted   = &sslOSSLErr{"PEM", 106, "NOT_ENCRYPTED", "not encrypted"}
	errPEMShortHeader    = &sslOSSLErr{"PEM", 112, "SHORT_HEADER", "short header"}
	errPEMNotDekInfo     = &sslOSSLErr{"PEM", 105, "NOT_DEK_INFO", "not dek info"}
	errPEMBadDecrypt     = &sslOSSLErr{"PEM", 101, "BAD_DECRYPT", "bad decrypt"}
	errPEMBadIVChars     = &sslOSSLErr{"PEM", 103, "BAD_IV_CHARS", "bad iv chars"}
	errPEMMissingDekIV   = &sslOSSLErr{"PEM", 129, "MISSING_DEK_IV", "missing dek iv"}
	errPEMUnexpectedIV   = &sslOSSLErr{"PEM", 130, "UNEXPECTED_DEK_IV", "unexpected dek iv"}
	errPEMUnsupportedEnc = &sslOSSLErr{"PEM", 114, "UNSUPPORTED_ENCRYPTION", "unsupported encryption"}
	errPEMASN1Lib        = &sslOSSLErr{"PEM", sslErrRFlagCommon | 13, "", "ASN1 lib"}
	errX509PEMLib        = &sslOSSLErr{"X509", sslErrRFlagCommon | 9, "", "PEM lib"}
	errX509NoCertOrCRL   = &sslOSSLErr{"X509", 136, "NO_CERTIFICATE_OR_CRL_FOUND", "no certificate or crl found"}
	errX509InvalidDir    = &sslOSSLErr{"X509", 113, "INVALID_DIRECTORY", "invalid directory"}
	errASN1NotEnoughData = &sslOSSLErr{"ASN1", 142, "NOT_ENOUGH_DATA", "not enough data"}
	errASN1HeaderTooLong = &sslOSSLErr{"ASN1", 123, "HEADER_TOO_LONG", "header too long"}
	errASN1TooLong       = &sslOSSLErr{"ASN1", 155, "TOO_LONG", "too long"}
	errASN1NestedASN1    = &sslOSSLErr{"ASN1", sslErrRFlagCommon | 266, "", "nested asn1 error"} // ERR_R_NESTED_ASN1_ERROR
	errASN1FieldMissing  = &sslOSSLErr{"ASN1", 121, "FIELD_MISSING", "field missing"}
	errSSLPEMLib         = &sslOSSLErr{"SSL", sslErrRFlagCommon | 9, "", "PEM lib"}
	errSSLEEKeyTooSmall  = &sslOSSLErr{"SSL", 399, "EE_KEY_TOO_SMALL", "ee key too small"}
	errSSLCAKeyTooSmall  = &sslOSSLErr{"SSL", 397, "CA_KEY_TOO_SMALL", "ca key too small"}
)

// sslBIO is a read-only memory BIO (data), or a file BIO (file), which
// reads the file as its lines are asked for.
type sslBIO struct {
	data []byte
	pos  int

	f       *os.File
	file    *bufio.Reader
	readErr error // the error of the last failed read: errno
}

// sslOpenFile is BIO_new_file(path, "r"), or "rb" on Windows: the error
// is the system error of opening the file.
func sslOpenFile(path string) (*sslBIO, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	return &sslBIO{f: f, file: bufio.NewReader(f)}, nil
}

// sslOpenDirFile is sslOpenFile for a file that the directory lookup finds:
// a regular file only, as the lookup runs in a handshake, with the lock of
// the store. sb is the sandbox of the interpreter whose code named the
// directory, or nil.
func sslOpenDirFile(sb *Sandbox, path string) (*sslBIO, error) {
	if sb != nil {
		data, err := sb.readFile(path)
		if err != nil {
			return nil, err
		}
		return &sslBIO{file: bufio.NewReader(bytes.NewReader(data))}, nil
	}
	f, err := open_regular(path)
	if err != nil {
		return nil, err
	}
	return &sslBIO{f: f, file: bufio.NewReader(f)}, nil
}

// sslReadFile is sslOpenFile for a file that the code of ts names, and reads
// it (sandboxReadFile).
func sslReadFile(ts *ThreadState, path string) (*sslBIO, error) {
	data, err := sandboxReadFile(ts, path)
	if err != nil {
		return nil, err
	}
	return &sslBIO{file: bufio.NewReader(bytes.NewReader(data))}, nil
}

// close is BIO_free of a file BIO.
func (b *sslBIO) close() {
	if b.f != nil {
		b.f.Close()
	}
}

// gets is BIO_gets(bp, buf, size): at most size-1 octets, up to and
// including a newline. A memory BIO returns them all (mem_gets); a file
// BIO reads them with fgets and returns them up to the first NUL
// (file_gets), and nothing where fgets fails.
func (b *sslBIO) gets(size int) []byte {
	if b.file != nil {
		var line []byte
		for len(line) < size-1 {
			c, err := b.file.ReadByte()
			if err != nil {
				if err != io.EOF {
					/* fgets returns NULL on a read error */
					b.readErr = err
					return nil
				}
				break
			}
			line = append(line, c)
			if c == '\n' {
				break
			}
		}
		return sslCStr(line)
	}
	if b.pos >= len(b.data) {
		return nil
	}
	end := b.pos
	for end < len(b.data) && end-b.pos < size-1 {
		end++
		if b.data[end-1] == '\n' {
			break
		}
	}
	line := b.data[b.pos:end]
	b.pos = end
	return line
}

// eof is BIO_eof of a memory BIO.
func (b *sslBIO) eof() bool {
	return b.pos >= len(b.data)
}

// read is BIO_read of a memory BIO: up to n octets, appended to buf.
func (b *sslBIO) read(buf []byte, n uint64) ([]byte, uint64) {
	if avail := uint64(len(b.data) - b.pos); n > avail {
		n = avail
	}
	buf = append(buf, b.data[b.pos:b.pos+int(n)]...)
	b.pos += int(n)
	return buf, n
}

// sslCharIsSigned is whether char is signed in the C ABI of the platform:
// it is on x86, MIPS, LoongArch and WebAssembly and in Apple's and
// Microsoft's ARM ABIs, and unsigned on other ARM platforms, PowerPC,
// s390x and RISC-V.
var sslCharIsSigned = func() bool {
	switch runtime.GOARCH {
	case "386", "amd64", "mips", "mipsle", "mips64", "mips64le", "loong64", "wasm":
		return true
	case "arm", "arm64":
		return runtime.GOOS == "darwin" || runtime.GOOS == "ios" || runtime.GOOS == "windows"
	}
	return false
}()

const (
	pemLineSize        = 255
	pemFlagEAYCompat   = 0x2
	pemBeginStr        = "-----BEGIN "
	pemEndStr          = "-----END "
	pemTailStr         = "-----\n"
	pemStringX509Old   = "X509 CERTIFICATE"
	pemStringX509      = "CERTIFICATE"
	pemStringX509Trust = "TRUSTED CERTIFICATE"
	pemStringX509CRL   = "X509 CRL"
	pemStringPKCS8     = "ENCRYPTED PRIVATE KEY"
	pemStringPKCS8Inf  = "PRIVATE KEY"
)

// sslSanitizeLine is sanitize_line with PEM_FLAG_EAY_COMPATIBLE, which
// PEM_read_bio uses: strip trailing white space and control characters and
// end the line with one newline. The octets are compared with ' ' as C
// chars, so where char is signed the octets from 0x80 are stripped too.
func sslSanitizeLine(line []byte, firstCall bool) []byte {
	l := append([]byte(nil), line...)
	if firstCall {
		if len(l) > 3 && l[0] == 0xEF && l[1] == 0xBB && l[2] == 0xBF {
			l = l[3:]
		}
	}
	n := len(l) - 1
	for n >= 0 && (l[n] <= ' ' || sslCharIsSigned && l[n] >= 0x80) {
		n--
	}
	return append(l[:n+1], '\n')
}

// sslPEMGetName is get_name.
func sslPEMGetName(bp *sslBIO) (string, error) {
	first := true
	for {
		raw := bp.gets(pemLineSize)
		if len(raw) == 0 {
			return "", errPEMNoStartLine
		}
		line := sslSanitizeLine(raw, first)
		first = false
		s := string(line)
		/* Allow leading empty or non-matching lines. */
		if strings.HasPrefix(s, pemBeginStr) && len(s) >= len(pemTailStr) && strings.HasSuffix(s, pemTailStr) {
			if len(s)-len(pemTailStr) < len(pemBeginStr) {
				continue
			}
			name := s[len(pemBeginStr) : len(s)-len(pemTailStr)]
			// The C string ends at a NUL.
			if k := strings.IndexByte(name, 0); k >= 0 {
				name = name[:k]
			}
			return name, nil
		}
	}
}

// sslPEMGetHeaderAndData is get_header_and_data: the header and the
// base64 text of the block called name. err nil with ok false is a failure
// that leaves no error.
func sslPEMGetHeaderAndData(bp *sslBIO, name string) (header, data []byte, err error, ok bool) {
	const (
		maybeHeader = iota
		inHeader
		postHeader
	)
	var headerB, dataB []byte
	tmp := &headerB
	gotHeader := maybeHeader
	end := false
	partial := false
	for {
		raw := bp.gets(pemLineSize)
		if len(raw) == 0 {
			return nil, nil, errPEMBadEndLine, false
		}
		prevPartial := partial
		partial = len(raw) == pemLineSize-1 && raw[pemLineSize-2] != '\n'
		if gotHeader == maybeHeader && bytes.IndexByte(raw, ':') >= 0 {
			gotHeader = inHeader
		}
		line := sslSanitizeLine(raw, false)

		/* Check for end of header. */
		if line[0] == '\n' {
			if !prevPartial {
				if gotHeader == postHeader {
					/* Another blank line is an error. */
					return nil, nil, errPEMBadEndLine, false
				}
				gotHeader = postHeader
				tmp = &dataB
			}
			continue
		}

		/* Check for end of stream (which means there is no header). */
		if bytes.HasPrefix(line, []byte(pemEndStr)) {
			p := string(line[len(pemEndStr):])
			if !strings.HasPrefix(p, name) || !strings.HasPrefix(p[len(name):], pemTailStr) {
				return nil, nil, errPEMBadEndLine, false
			}
			if gotHeader == maybeHeader {
				headerB, dataB = dataB, headerB
			}
			break
		} else if end {
			/* Malformed input; short line not at end of data. */
			return nil, nil, errPEMBadEndLine, false
		}
		/* BIO_puts writes the line up to a NUL */
		*tmp = append(*tmp, sslCStr(line)...)
		if gotHeader == postHeader {
			/* 65 includes the trailing newline */
			if len(line) > 65 {
				return nil, nil, nil, false
			}
			if len(line) < 65 {
				end = true
			}
		}
	}
	return headerB, dataB, nil, true
}

// sslBase64Class is conv_ascii2bin of crypto/evp/encode.c: the value of a
// base64 digit (and 0 for '='), or one of the classes below.
const (
	b64WS    = 0xE0
	b64EOLN  = 0xF0
	b64CR    = 0xF1
	b64EOF   = 0xF2
	b64Error = 0xFF
)

func sslConvASCII2Bin(c byte) int {
	switch {
	case c&0x80 != 0:
		return b64Error
	case c >= 'A' && c <= 'Z':
		return int(c - 'A')
	case c >= 'a' && c <= 'z':
		return int(c-'a') + 26
	case c >= '0' && c <= '9':
		return int(c-'0') + 52
	case c == '+':
		return 62
	case c == '/':
		return 63
	case c == '=':
		return 0
	case c == '\t' || c == ' ':
		return b64WS
	case c == '\n':
		return b64EOLN
	case c == '\r':
		return b64CR
	case c == '-':
		return b64EOF
	}
	return b64Error
}

func sslB64NotBase64(v int) bool { return v|0x13 == 0xF3 }

// sslEVPDecode is EVP_DecodeInit, one EVP_DecodeUpdate over in and
// EVP_DecodeFinal: the decoded octets, ok false where either fails.
func sslEVPDecode(in []byte) ([]byte, bool) {
	var d []byte
	eof := 0
	var out []byte
	block := func() bool {
		// evp_decodeblock_int over the saved digits, with eof pad
		// characters at the end
		if len(d)%4 != 0 {
			return false
		}
		for k := 0; k+4 <= len(d); k += 4 {
			v := [4]int{}
			for j := 0; j < 4; j++ {
				v[j] = sslConvASCII2Bin(d[k+j])
			}
			n := v[0]<<18 | v[1]<<12 | v[2]<<6 | v[3]
			out = append(out, byte(n>>16), byte(n>>8), byte(n))
		}
		pad := 0
		if len(d) > 0 && d[len(d)-1] == '=' {
			pad++
			if len(d) > 1 && d[len(d)-2] == '=' {
				pad++
			}
		}
		decoded := len(d)/4*3 - pad
		if decoded == 0 && eof > 0 {
			return false
		}
		out = out[:len(out)-pad]
		d = d[:0]
		return true
	}
	seof := false
	for _, c := range in {
		v := sslConvASCII2Bin(c)
		if v == b64Error {
			return nil, false
		}
		if c == '=' {
			eof++
		} else if eof > 0 && !sslB64NotBase64(v) {
			/* More data after padding. */
			return nil, false
		}
		if eof > 2 {
			return nil, false
		}
		if v == b64EOF {
			seof = true
			break
		}
		/* Only save valid base64 characters. */
		if !sslB64NotBase64(v) {
			d = append(d, c)
		}
		if len(d) == 64 {
			if !block() {
				return nil, false
			}
		}
	}
	if len(d) > 0 {
		if len(d)&3 == 0 {
			if !block() {
				return nil, false
			}
		} else if seof {
			/* EOF in the middle of a base64 block. */
			return nil, false
		}
	}
	// EVP_DecodeFinal
	if len(d) != 0 {
		return nil, false
	}
	return out, true
}

// sslPEMReadBioEx is PEM_read_bio_ex with PEM_FLAG_EAY_COMPATIBLE: the
// name, header and decoded data of the next PEM block. A nil error with ok
// false is a failure that raises nothing (a block with no data).
func sslPEMReadBioEx(bp *sslBIO) (name string, header, data []byte, err error, ok bool) {
	if name, err = sslPEMGetName(bp); err != nil {
		return "", nil, nil, err, false
	}
	header, text, err, ok := sslPEMGetHeaderAndData(bp, name)
	if !ok {
		return "", nil, nil, err, false
	}
	/* There was no data in the PEM file */
	if len(text) == 0 {
		return "", nil, nil, nil, false
	}
	decoded, ok := sslEVPDecode(text)
	if !ok {
		return "", nil, nil, errPEMBadBase64, false
	}
	/* PEM_MALLOC of no octets returns NULL, a failure with no error */
	if len(decoded) == 0 {
		return "", nil, nil, nil, false
	}
	return name, header, decoded, nil, true
}

// sslStrspn and sslStrcspn are strspn and strcspn.
func sslStrspn(s []byte, set string) int {
	n := 0
	for n < len(s) && strings.IndexByte(set, s[n]) >= 0 {
		n++
	}
	return n
}

func sslStrcspn(s []byte, set string) int {
	n := 0
	for n < len(s) && strings.IndexByte(set, s[n]) < 0 {
		n++
	}
	return n
}

// sslPEMGetEVPCipherInfo is PEM_get_EVP_CIPHER_INFO: whether the header
// names an encryption, with a cipher EVP_get_cipherbyname knows and the IV
// that load_iv reads. ok is false where OpenSSL returns 0, with err nil
// where it raises no error (a Proc-Type other than "4,").
func sslPEMGetEVPCipherInfo(header []byte) (encrypted bool, err error, ok bool) {
	h := sslCStr(header)
	if len(h) == 0 || h[0] == '\n' {
		return false, nil, true
	}
	if !bytes.HasPrefix(h, []byte("Proc-Type:")) {
		return false, errPEMNotProcType, false
	}
	h = h[len("Proc-Type:"):]
	h = h[sslStrspn(h, " \t"):]
	if len(h) < 2 || h[0] != '4' || h[1] != ',' {
		return false, nil, false
	}
	h = h[2:]
	h = h[sslStrspn(h, " \t"):]

	/* We expect "ENCRYPTED" followed by optional white-space + line break */
	if !bytes.HasPrefix(h, []byte("ENCRYPTED")) || sslStrspn(h[len("ENCRYPTED"):], " \t\r\n") == 0 {
		return false, errPEMNotEncrypted, false
	}
	h = h[len("ENCRYPTED"):]
	h = h[sslStrspn(h, " \t\r"):]
	if len(h) == 0 || h[0] != '\n' {
		return false, errPEMShortHeader, false
	}
	h = h[1:]

	/*-
	 * https://tools.ietf.org/html/rfc1421#section-4.6.1.3
	 * We expect "DEK-Info: algo[,hex-parameters]"
	 */
	if !bytes.HasPrefix(h, []byte("DEK-Info:")) {
		return false, errPEMNotDekInfo, false
	}
	h = h[len("DEK-Info:"):]
	h = h[sslStrspn(h, " \t"):]

	/*
	 * DEK-INFO is a comma-separated combination of algorithm name and optional
	 * parameters.
	 */
	n := sslStrcspn(h, " \t,")
	ivlen, found := sslEVPGetCipherIVLength(h[:n])
	h = h[n:]
	h = h[sslStrspn(h, " \t"):]

	if !found {
		return false, errPEMUnsupportedEnc, false
	}
	if ivlen > 0 {
		if len(h) == 0 || h[0] != ',' {
			return false, errPEMMissingDekIV, false
		}
		h = h[1:]
	} else if len(h) > 0 && h[0] == ',' {
		return false, errPEMUnexpectedIV, false
	}

	/* load_iv */
	for i := 0; i < ivlen*2; i++ {
		if i >= len(h) || sslHexchar2int(h[i]) < 0 {
			return false, errPEMBadIVChars, false
		}
	}
	return true, nil, true
}

// sslPEMCheckPEM is check_pem for the names _ssl reads: nm is acceptable
// where name is wanted.
func sslPEMCheckPEM(nm, name string) bool {
	if nm == name {
		return true
	}
	/* Make PEM_STRING_EVP_PKEY match any private key */
	if name == pemStringX509 {
		return nm == pemStringX509Old
	}
	if name == pemStringX509Trust {
		return nm == pemStringX509Old || nm == pemStringX509
	}
	return false
}

// sslPEMBytesReadBio is PEM_bytes_read_bio followed by PEM_do_header: the
// data of the next block acceptable as name.
func sslPEMBytesReadBio(bp *sslBIO, name string) ([]byte, error, bool) {
	for {
		nm, header, data, err, ok := sslPEMReadBioEx(bp)
		if !ok {
			return nil, err, false
		}
		if !sslPEMCheckPEM(nm, name) {
			continue
		}
		enc, err, ok := sslPEMGetEVPCipherInfo(header)
		if !ok {
			return nil, err, false
		}
		if enc {
			return nil, errPEMBadDecrypt, false
		}
		return data, nil, true
	}
}

// sslPEMReadBioX509 is PEM_read_bio_X509 (aux false, d2i_X509) or
// PEM_read_bio_X509_AUX (aux true, d2i_X509_AUX).
func sslPEMReadBioX509(bp *sslBIO, aux bool) (*sslX509, error) {
	name := pemStringX509
	if aux {
		name = pemStringX509Trust
	}
	data, err, ok := sslPEMBytesReadBio(bp, name)
	if !ok {
		return nil, err
	}
	var x *sslX509
	if aux {
		x, err = sslD2iX509Aux(data)
	} else {
		x, _, err = sslD2iX509(data)
	}
	if err != nil {
		return nil, errPEMASN1Lib
	}
	return x, nil
}

// sslPEMReadBioX509CRL is PEM_read_bio_X509_CRL.
func sslPEMReadBioX509CRL(bp *sslBIO) (*sslX509CRL, error) {
	data, err, ok := sslPEMBytesReadBio(bp, pemStringX509CRL)
	if !ok {
		return nil, err
	}
	crl, _, err := sslD2iX509CRL(data)
	if err != nil {
		return nil, errPEMASN1Lib
	}
	return crl, nil
}

// sslX509Info is X509_INFO.
type sslX509Info struct {
	x509   *sslX509
	crl    *sslX509CRL
	hasKey bool
}

// sslPEMX509InfoReadBio is PEM_X509_INFO_read_bio_ex. ok false is a NULL
// return.
func sslPEMX509InfoReadBio(bp *sslBIO) ([]*sslX509Info, bool) {
	var ret []*sslX509Info
	xi := &sslX509Info{}
	for {
		name, header, data, err, ok := sslPEMReadBioEx(bp)
		if !ok {
			if err == errPEMNoStartLine {
				break
			}
			return nil, false
		}
	start:
		var decode func() bool
		switch {
		case name == pemStringX509 || name == pemStringX509Old || name == pemStringX509Trust:
			if xi.x509 != nil {
				ret = append(ret, xi)
				xi = &sslX509Info{}
				goto start
			}
			trusted := name == pemStringX509Trust
			decode = func() bool {
				var x *sslX509
				var err error
				if trusted {
					x, err = sslD2iX509Aux(data)
				} else {
					x, _, err = sslD2iX509(data)
				}
				if err != nil {
					return false
				}
				xi.x509 = x
				return true
			}
		case name == pemStringX509CRL:
			if xi.crl != nil {
				ret = append(ret, xi)
				xi = &sslX509Info{}
				goto start
			}
			decode = func() bool {
				crl, _, err := sslD2iX509CRL(data)
				if err != nil {
					return false
				}
				xi.crl = crl
				return true
			}
		case strings.Contains(name, pemStringPKCS8Inf):
			if xi.hasKey {
				ret = append(ret, xi)
				xi = &sslX509Info{}
				goto start
			}
			xi.hasKey = true
			raw := len(sslCStr(header)) > 10 || name == pemStringPKCS8
			if raw {
				/* encrypted key data */
				if _, _, ok := sslPEMGetEVPCipherInfo(header); !ok {
					return nil, false
				}
				continue
			}
			keyName := name
			decode = func() bool { return sslParsePrivateKeyLike(keyName, data) }
		}
		if decode != nil {
			enc, _, ok := sslPEMGetEVPCipherInfo(header)
			if !ok || enc {
				return nil, false
			}
			if !decode() {
				return nil, false
			}
		}
	}
	/* if the last one hasn't been pushed yet and there is anything in it then add it to the stack ... */
	if xi.x509 != nil || xi.crl != nil || xi.hasKey {
		ret = append(ret, xi)
	}
	return ret, true
}

// sslParsePrivateKeyLike stands for d2i_AutoPrivateKey and
// d2i_PrivateKey_ex of the key type a "... PRIVATE KEY" block names.
func sslParsePrivateKeyLike(name string, der []byte) bool {
	switch name {
	case "RSA PRIVATE KEY":
		_, err := x509.ParsePKCS1PrivateKey(der)
		return err == nil
	case "EC PRIVATE KEY":
		_, err := x509.ParseECPrivateKey(der)
		return err == nil
	}
	if _, err := x509.ParsePKCS8PrivateKey(der); err == nil {
		return true
	}
	if _, err := x509.ParsePKCS1PrivateKey(der); err == nil {
		return true
	}
	_, err := x509.ParseECPrivateKey(der)
	return err == nil
}

// sslASN1D2iReadBio is asn1_d2i_read_bio over a memory BIO: the octets of
// the next object, read a header at a time, an indefinite length object
// up to the end-of-contents octets that end it. A nil error with ok false
// is the end of the data where an object would start.
func sslASN1D2iReadBio(bp *sslBIO) ([]byte, error, bool) {
	const (
		headerSize       = 2         // HEADER_SIZE
		chunkInitialSize = 16 * 1024 // ASN1_CHUNK_INITIAL_SIZE
	)
	var b []byte
	want := uint64(headerSize)
	var eos uint32
	var off, length uint64

	for {
		diff := length - off
		if want >= diff {
			want -= diff
			var i uint64
			b, i = bp.read(b, want)
			if i == 0 {
				/*
				 * An EOF in the middle of an object, or while still inside
				 * an indefinite-length constructed value awaiting its
				 * end-of-contents octets, means the input is truncated.
				 * Only a clean EOF at a top-level object boundary is the
				 * normal end of input, which raises no error.
				 */
				if diff != 0 || eos != 0 {
					return nil, errASN1NotEnoughData, false
				}
				return nil, nil, false
			}
			length += i
			if i < want {
				continue
			}
		}
		/* else data already loaded */

		/* make sure there is enough data for a complete header */
		p := b[off:length]
		q := 0
		diff = length - off
		if diff < 2 {
			/* Failed sanity check */
			return nil, errASN1NotEnoughData, false
		}

		diff--
		q++
		if p[0]&0x1f == 0x1f {
			/* Multi-byte tag.  See if we have the whole thing yet */
			i := 0
			for {
				if i > 4 {
					/* The tag value must fit into int */
					return nil, errASN1HeaderTooLong, false
				}
				i++
				diff--
				if diff == 0 {
					break
				}
				c := p[q]
				q++
				if c&0x80 == 0 {
					break
				}
			}
			if diff == 0 {
				/*
				 * End of current data, will need at least 1 more byte for
				 * length.  2 if the tag is still incomplete
				 */
				want = uint64(q) + 2
				if p[q]&0x80 != 0 {
					want++
				}
				continue
			}
		}

		/* Check the length.  This should also work for indefinite length */
		diff--
		if p[q]&0x80 != 0 {
			i := uint64(p[q] & 0x7f)
			if i > uint64(sslSizeofLong) {
				return nil, errASN1TooLong, false
			}
			if i > diff {
				want = uint64(q) + i + 1
				continue
			}
		}

		/*
		 * We have a complete header now, assuming we didn't hit EOF. Parse
		 * the tag and length
		 */
		h := sslASN1GetObject(p, len(p))
		if h.reason != 0 && h.reason != sslASN1RTooLong {
			return nil, errASN1HeaderTooLong, false
		}
		off += uint64(h.hdrlen) /* end of data */

		if h.inf {
			/* no data body so go round again */
			if eos == math.MaxUint32 {
				return nil, errASN1HeaderTooLong, false
			}
			eos++
			want = headerSize
		} else if eos != 0 && h.length == 0 && h.tag == 0 {
			/* eos value, so go back and read another header */
			eos--
			if eos == 0 {
				break
			}
			want = headerSize
		} else {
			/* suck in slen bytes of data */
			want = h.length
			if want > length-off {
				chunkMax := uint64(chunkInitialSize)

				want -= length - off
				if want > math.MaxInt32 || length+want < length {
					return nil, errASN1TooLong, false
				}
				for want > 0 {
					/*
					 * Read content in chunks of increasing size
					 * so we can return an error for EOF without
					 * having to allocate the entire content length
					 * in one go.
					 */
					chunk := min(want, chunkMax)
					want -= chunk
					for chunk > 0 {
						var i uint64
						b, i = bp.read(b, chunk)
						if i == 0 {
							return nil, errASN1NotEnoughData, false
						}
						length += i
						chunk -= i
					}
					if chunkMax < math.MaxInt32/2 {
						chunkMax *= 2
					}
				}
			}
			if off+h.length < off {
				return nil, errASN1TooLong, false
			}
			off += h.length
			if eos == 0 {
				break
			}
			want = headerSize
		}
	}

	if off > math.MaxInt32 {
		return nil, errASN1TooLong, false
	}
	return b[:off], nil, true
}

// sslD2iX509Bio is d2i_X509_bio.
func sslD2iX509Bio(bp *sslBIO) (*sslX509, error, bool) {
	der, err, ok := sslASN1D2iReadBio(bp)
	if !ok {
		return nil, err, false
	}
	x, _, derr := sslD2iX509(der)
	if derr != nil {
		top, _, perr := sslParseDER(der)
		if perr == nil && top.class == 0 && top.tag == 16 && top.constructed && len(top.content) == 0 {
			return nil, errASN1FieldMissing, false
		}
		return nil, errASN1NestedASN1, false
	}
	return x, nil, true
}

// The X509_OBJECT types.
const (
	x509LUX509 = 1
	x509LUCRL  = 2
)

// sslX509Object is X509_OBJECT.
type sslX509Object struct {
	typ  int
	x509 *sslX509
	crl  *sslX509CRL
}

// name is the subject of a certificate or the issuer of a CRL.
func (o *sslX509Object) name() []byte {
	if o.typ == x509LUX509 {
		return o.x509.subjectCan
	}
	return o.crl.issuerCan
}

// sslX509ObjectCmp is x509_object_cmp: by type, then by name
// (X509_subject_name_cmp, X509_CRL_cmp).
func sslX509ObjectCmp(a, b *sslX509Object) int {
	if ret := a.typ - b.typ; ret != 0 {
		return ret
	}
	return sslX509NameCmp(a.name(), b.name())
}

// sslByDirEntry is BY_DIR_ENTRY: a directory and the last suffix loaded
// for each CRL issuer hash.
type sslByDirEntry struct {
	dir     string
	dirType int
	hashes  map[uint32]int
	sb      *Sandbox // orochi: the sandbox the files are read in, or nil
}

// sslX509Store is X509_STORE as _ssl uses it: the object stack, whether a
// file lookup and a directory lookup have been added, and the directories
// of the latter. mu is the store lock; a verification holds it from start
// to end.
type sslX509Store struct {
	mu        sync.Mutex
	objs      []*sslX509Object
	sorted    bool
	hasFile   bool
	hasDir    bool
	dirs      []*sslByDirEntry
	lookupDir int // index of the dir lookup in get_cert_methods, -1 if none
}

func newSSLX509Store() *sslX509Store {
	return &sslX509Store{lookupDir: -1}
}

// sortLocked is sk_X509_OBJECT_sort.
func (st *sslX509Store) sortLocked() {
	if st.sorted {
		return
	}
	sort.SliceStable(st.objs, func(i, j int) bool { return sslX509ObjectCmp(st.objs[i], st.objs[j]) < 0 })
	st.sorted = true
}

// findLocked is sk_X509_OBJECT_find: the first object equal to x by
// x509_object_cmp (a binary search for the first match on a sorted stack
// and a linear one otherwise find the same object), -1 if none.
func (st *sslX509Store) findLocked(x *sslX509Object) int {
	for i, o := range st.objs {
		if sslX509ObjectCmp(x, o) == 0 {
			return i
		}
	}
	return -1
}

// retrieveMatchLocked is X509_OBJECT_retrieve_match.
func (st *sslX509Store) retrieveMatchLocked(x *sslX509Object) *sslX509Object {
	idx := st.findLocked(x)
	if idx < 0 {
		return nil
	}
	for i := idx; i < len(st.objs); i++ {
		obj := st.objs[i]
		if sslX509ObjectCmp(obj, x) != 0 {
			return nil
		}
		if x.typ == x509LUX509 {
			if sslX509Cmp(obj.x509, x.x509) == 0 {
				return obj
			}
		} else if x.typ == x509LUCRL {
			if sslX509CRLMatch(obj.crl, x.crl) == 0 {
				return obj
			}
		}
	}
	return nil
}

// addLocked is x509_store_add.
func (st *sslX509Store) addLocked(obj *sslX509Object) {
	if st.retrieveMatchLocked(obj) != nil {
		return
	}
	st.objs = append(st.objs, obj)
	st.sorted = false
}

// addCertLocked is X509_STORE_add_cert.
func (st *sslX509Store) addCertLocked(x *sslX509) {
	st.addLocked(&sslX509Object{typ: x509LUX509, x509: x})
}

// addCRLLocked is X509_STORE_add_crl.
func (st *sslX509Store) addCRLLocked(crl *sslX509CRL) {
	st.addLocked(&sslX509Object{typ: x509LUCRL, crl: crl})
}

// idxCntLocked is x509_object_idx_cnt on a sorted stack: the first index
// of the objects of the type and name and their number.
func (st *sslX509Store) idxCntLocked(typ int, name []byte) (int, int) {
	idx := -1
	cnt := 0
	for i, o := range st.objs {
		if o.typ != typ {
			continue
		}
		if sslX509NameCmp(name, o.name()) == 0 {
			if idx < 0 {
				idx = i
			}
			cnt++
		}
	}
	return idx, cnt
}

// retrieveBySubjectLocked is X509_OBJECT_retrieve_by_subject.
func (st *sslX509Store) retrieveBySubjectLocked(typ int, name []byte) *sslX509Object {
	idx, _ := st.idxCntLocked(typ, name)
	if idx < 0 {
		return nil
	}
	return st.objs[idx]
}

// getBySubjectLocked is ossl_x509_store_ctx_get_by_subject: 1 with the
// object when one is found, 0 if not. name is the canonical encoding.
func (st *sslX509Store) getBySubjectLocked(typ int, name []byte) (int, *sslX509Object) {
	/* Should already be sorted...but just in case */
	st.sortLocked()
	tmp := st.retrieveBySubjectLocked(typ, name)
	if tmp == nil || typ == x509LUCRL {
		if st.hasDir {
			if obj := st.dirGetBySubjectLocked(typ, name); obj != nil {
				tmp = obj
			}
		}
		if tmp == nil {
			return 0, nil
		}
	}
	return 1, tmp
}

// get1CertsLocked is X509_STORE_CTX_get1_certs.
func (st *sslX509Store) get1CertsLocked(name []byte) []*sslX509 {
	st.sortLocked()
	idx, cnt := st.idxCntLocked(x509LUX509, name)
	if idx < 0 {
		/*
		 * Nothing found in cache: do lookup to possibly add new objects to
		 * cache
		 */
		if i, _ := st.getBySubjectLocked(x509LUX509, name); i <= 0 {
			return nil
		}
		st.sortLocked()
		idx, cnt = st.idxCntLocked(x509LUX509, name)
	}
	if idx < 0 {
		return nil
	}
	out := make([]*sslX509, 0, cnt)
	for i := 0; i < cnt; i++ {
		out = append(out, st.objs[idx+i].x509)
	}
	return out
}

// get1CRLsLocked is X509_STORE_CTX_get1_crls.
func (st *sslX509Store) get1CRLsLocked(name []byte) []*sslX509CRL {
	/* Always do lookup to possibly add new CRLs to cache */
	if i, _ := st.getBySubjectLocked(x509LUCRL, name); i == 0 {
		return nil
	}
	st.sortLocked()
	idx, cnt := st.idxCntLocked(x509LUCRL, name)
	if idx < 0 {
		return nil
	}
	out := make([]*sslX509CRL, 0, cnt)
	for i := 0; i < cnt; i++ {
		out = append(out, st.objs[idx+i].crl)
	}
	return out
}

// errnoOr is the error of a failed load of the file: the system error of
// a read that failed (errno, which _ssl raises as an OSError when it is
// set), else err.
func (b *sslBIO) errnoOr(err error) error {
	if b.readErr != nil {
		return b.readErr
	}
	return err
}

// loadCertCRLFileLocked is X509_load_cert_crl_file_ex(ctx, file,
// X509_FILETYPE_PEM): the number of objects added, and the error: an
// *sslOSSLErr, or the system error of opening or reading the file.
func (st *sslX509Store) loadCertCRLFileLocked(file string) (int, error) {
	inf, err := sslReadX509InfoFile(file)
	if err != nil {
		return 0, err
	}
	return st.addX509InfoLocked(inf), nil
}

// sslReadX509InfoFile is the part of X509_load_cert_crl_file_ex that reads
// file, which takes no lock: the certificates and CRLs of the file, at least
// one.
func sslReadX509InfoFile(file string) ([]*sslX509Info, error) {
	in, err := sslOpenFile(file)
	if err != nil {
		return nil, err
	}
	return sslReadX509Info(in)
}

// sslReadX509Info is sslReadX509InfoFile for an open file, which it closes.
func sslReadX509Info(in *sslBIO) ([]*sslX509Info, error) {
	inf, ok := sslPEMX509InfoReadBio(in)
	in.close()
	if !ok {
		return nil, in.errnoOr(errX509PEMLib)
	}
	for _, itmp := range inf {
		if itmp.x509 != nil || itmp.crl != nil {
			return inf, nil
		}
	}
	return nil, in.errnoOr(errX509NoCertOrCRL)
}

// addX509InfoLocked is the part of X509_load_cert_crl_file_ex that adds what
// it read to the store, and returns the number of objects.
func (st *sslX509Store) addX509InfoLocked(inf []*sslX509Info) int {
	count := 0
	for _, itmp := range inf {
		if itmp.x509 != nil {
			st.addCertLocked(itmp.x509)
			count++
		}
		if itmp.crl != nil {
			st.addCRLLocked(itmp.crl)
			count++
		}
	}
	return count
}

// loadCertFileLocked is X509_load_cert_file_ex(ctx, file,
// X509_FILETYPE_PEM), which the directory lookup uses.
func (st *sslX509Store) loadCertFileLocked(sb *Sandbox, file string) int {
	in, err := sslOpenDirFile(sb, file)
	if err != nil {
		return 0
	}
	defer in.close()
	count := 0
	for {
		x, err := sslPEMReadBioX509(in, true)
		if x == nil {
			if err == errPEMNoStartLine && count > 0 {
				break
			}
			return 0
		}
		st.addCertLocked(x)
		count++
	}
	return count
}

// loadCRLFileLocked is X509_load_crl_file(ctx, file, X509_FILETYPE_PEM).
func (st *sslX509Store) loadCRLFileLocked(sb *Sandbox, file string) int {
	in, err := sslOpenDirFile(sb, file)
	if err != nil {
		return 0
	}
	defer in.close()
	count := 0
	for {
		crl, err := sslPEMReadBioX509CRL(in)
		if crl == nil {
			if err == errPEMNoStartLine && count > 0 {
				break
			}
			return 0
		}
		st.addCRLLocked(crl)
		count++
	}
	return count
}

// sslListSeparator is LIST_SEPARATOR_CHAR.
func sslListSeparator() byte {
	if runtime.GOOS == "windows" {
		return ';'
	}
	return ':'
}

// addCertDirLocked is add_cert_dir.
func (st *sslX509Store) addCertDirLocked(dir string, typ int) error {
	return st.addCertDirSandboxLocked(dir, typ, nil)
}

// addCertDirSandboxLocked is addCertDirLocked of directories that the code
// of an interpreter with the sandbox sb names (nil for none): the lookups
// read their files in the sandbox.
func (st *sslX509Store) addCertDirSandboxLocked(dir string, typ int, sb *Sandbox) error {
	if dir == "" || dir[0] == 0 {
		return errX509InvalidDir
	}
	if k := strings.IndexByte(dir, 0); k >= 0 {
		dir = dir[:k]
	}
	sep := sslListSeparator()
	for _, d := range strings.Split(dir, string(sep)) {
		if d == "" {
			continue
		}
		dup := false
		for _, ent := range st.dirs {
			if ent.dir == d {
				dup = true
				break
			}
		}
		if dup {
			continue
		}
		st.dirs = append(st.dirs, &sslByDirEntry{dir: d, dirType: 1, hashes: map[uint32]int{}, sb: sb})
	}
	return nil
}

// addDirLookupLocked is X509_STORE_add_lookup(store, X509_LOOKUP_hash_dir())
// followed by X509_LOOKUP_add_dir(lookup, dir, X509_FILETYPE_PEM).
func (st *sslX509Store) addDirLookupLocked(dir string, sb *Sandbox) error {
	st.hasDir = true
	return st.addCertDirSandboxLocked(dir, 1, sb)
}

// dirGetBySubjectLocked is get_cert_by_subject_ex of the directory lookup.
// The hash is X509_NAME_hash_ex of the name, the SHA-1 of its canonical
// encoding.
func (st *sslX509Store) dirGetBySubjectLocked(typ int, name []byte) *sslX509Object {
	postfix := ""
	if typ == x509LUCRL {
		postfix = "r"
	}
	h := sslX509NameHashCanon(name)
	var found *sslX509Object
	for _, ent := range st.dirs {
		k := 0
		hasEnt := false
		if typ == x509LUCRL {
			if suffix, present := ent.hashes[h]; present {
				k = suffix
				hasEnt = true
			}
		}
		for {
			path := ent.dir + "/" + sslHex8(h) + "." + postfix + strconv.Itoa(k)
			if ent.sb != nil {
				// orochi: the files of a directory of the code of a
				// sandboxed interpreter are read in its sandbox.
				if ent.sb.exists(path, false) != nil {
					break
				}
				if ent.sb.exists(path, true) != nil {
					k++
					continue
				}
			} else {
				if _, err := os.Lstat(path); err != nil {
					break /* file does not exist, not even a symlink */
				}
				if runtime.GOOS != "windows" {
					if _, err := os.Stat(path); err != nil {
						k++
						continue /* symlink is broken: following it went wrong */
					}
				}
			}
			if typ == x509LUX509 {
				st.loadCertFileLocked(ent.sb, path)
			} else {
				st.loadCRLFileLocked(ent.sb, path)
			}
			/* gracefully skip found file if cert/CRL fails to load. */
			k++
		}
		/* we have added it to the cache so now pull it out again */
		var tmp *sslX509Object
		if k > 0 {
			stmp := &sslX509Object{typ: typ}
			if typ == x509LUX509 {
				stmp.x509 = &sslX509{subjectCan: name}
			} else {
				stmp.crl = &sslX509CRL{issuerCan: name}
			}
			if j := st.findLocked(stmp); j >= 0 {
				tmp = st.objs[j]
			}
		}
		/* If a CRL, update the last file suffix added for this. */
		if typ == x509LUCRL && k > 0 {
			if !hasEnt || ent.hashes[h] < k {
				ent.hashes[h] = k
			}
		}
		if tmp != nil {
			found = tmp
			break
		}
	}
	/* If we changed anything, resort the objects for faster lookup */
	st.sortLocked()
	return found
}

func sslHex8(h uint32) string {
	s := strconv.FormatUint(uint64(h), 16)
	return strings.Repeat("0", 8-len(s)) + s
}

// sslOpenSSLDefaultPaths is X509_get_default_cert_file and
// X509_get_default_cert_dir of the OpenSSL CPython is linked with. The
// OPENSSLDIR is chosen at run time: on macOS the first of Homebrew's
// OpenSSL 3 directories that exists, then /etc/ssl; on Linux the directory
// of the first CA bundle of Go's list (crypto/x509/root_linux.go) that
// exists, with that bundle as the default file.
func sslOpenSSLDefaultPaths() (string, string) {
	switch runtime.GOOS {
	case "darwin":
		for _, d := range []string{"/opt/homebrew/etc/openssl@3", "/usr/local/etc/openssl@3", "/etc/ssl"} {
			if fi, err := os.Stat(d); err == nil && fi.IsDir() {
				return d + "/cert.pem", d + "/certs"
			}
		}
		return "/etc/ssl/cert.pem", "/etc/ssl/certs"
	case "windows":
		d := `C:\Program Files\Common Files\SSL`
		return d + `\cert.pem`, d + `\certs`
	case "linux":
		for _, f := range []string{
			"/etc/ssl/certs/ca-certificates.crt",
			"/etc/pki/tls/certs/ca-bundle.crt",
			"/etc/ssl/ca-bundle.pem",
			"/etc/pki/tls/cacert.pem",
			"/etc/pki/ca-trust/extracted/pem/tls-ca-bundle.pem",
			"/etc/ssl/cert.pem",
		} {
			if _, err := os.Stat(f); err == nil {
				d := filepath.Dir(f)
				if filepath.Base(d) == "certs" {
					return f, d
				}
				return f, d + "/certs"
			}
		}
		return "/usr/local/ssl/cert.pem", "/usr/local/ssl/certs"
	}
	return "/etc/ssl/cert.pem", "/etc/ssl/certs"
}

// setDefaultPaths is X509_STORE_set_default_paths_ex: the default file (or
// $SSL_CERT_FILE) and directory (or $SSL_CERT_DIR), errors ignored. The file
// is read without the lock of the store.
func (st *sslX509Store) setDefaultPaths() {
	cafile, capath := sslOpenSSLDefaultPaths()
	/* ossl_safe_getenv: a variable set to "" is used as it is */
	if f, ok := os.LookupEnv("SSL_CERT_FILE"); ok {
		cafile = f
	}
	inf, _ := sslReadX509InfoFile(cafile)
	st.mu.Lock()
	defer st.mu.Unlock()
	st.hasFile = true
	st.addX509InfoLocked(inf)
	st.hasDir = true
	if d, ok := os.LookupEnv("SSL_CERT_DIR"); ok {
		capath = d
	}
	st.addCertDirLocked(capath, 1)
}

// sslAddCACertsError is the error _add_ca_certs raises: msg set is a
// message of its own (_setSSLError(msg, 0, ...)); otherwise err is the
// last OpenSSL error.
type sslAddCACertsError struct {
	msg  string
	last *sslOSSLErr
}

// addCACerts is addCACertsLocked with the lock.
func (st *sslX509Store) addCACerts(data []byte, pem bool) *sslAddCACertsError {
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.addCACertsLocked(data, pem)
}

// objects is objectsLocked with the lock.
func (st *sslX509Store) objects() []*sslX509Object {
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.objectsLocked()
}

// addCACertsLocked is _add_ca_certs of CPython's _ssl.c over the store:
// the PEM (pem true) or DER certificates of data. A nil result is
// success.
func (st *sslX509Store) addCACertsLocked(data []byte, pem bool) *sslAddCACertsError {
	biobuf := &sslBIO{data: data}
	loaded := 0
	wasBioEOF := false
	var last error
	for {
		var cert *sslX509
		if !pem {
			if biobuf.eof() {
				wasBioEOF = true
				break
			}
			var ok bool
			cert, last, ok = sslD2iX509Bio(biobuf)
			if !ok {
				break
			}
		} else {
			cert, last = sslPEMReadBioX509(biobuf, false)
			if cert == nil {
				break
			}
		}
		st.addCertLocked(cert)
		loaded++
	}
	if loaded == 0 {
		msg := "no start line: cadata does not contain a certificate"
		if !pem {
			msg = "not enough data: cadata does not contain a certificate"
		}
		return &sslAddCACertsError{msg: msg}
	}
	e, _ := last.(*sslOSSLErr)
	switch {
	case !pem && wasBioEOF:
		/* EOF ASN1 file, not an error */
		return nil
	case pem && e == errPEMNoStartLine:
		/* EOF PEM file, not an error */
		return nil
	case e != nil:
		return &sslAddCACertsError{last: e}
	}
	return nil
}

// objectsLocked is X509_STORE_get1_objects: the objects in their current
// order.
func (st *sslX509Store) objectsLocked() []*sslX509Object {
	return append([]*sslX509Object(nil), st.objs...)
}

// Translates pydantic-core's src/serializers/config.rs: how the texts of
// bytes, dates, durations and special floats are written.

package pydantic

import (
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/i2y/orochi/internal/vm"
)

// temporalMode is TemporalMode.
type temporalMode uint8

const (
	temporalISO8601 temporalMode = iota
	temporalSeconds
	temporalMilliseconds
)

// bytesMode is BytesMode.
type bytesMode uint8

const (
	bytesUTF8 bytesMode = iota
	bytesBase64
	bytesHex
)

// infNanMode is InfNanMode. The zero value is null, its default for a
// serializer; that of a serConfig is constants.
type infNanMode uint8

const (
	infNanNull infNanMode = iota
	infNanConstants
	infNanStrings
)

// serConfig is SerializationConfig.
type serConfig struct {
	temporal  temporalMode
	timedelta temporalMode
	bytes     bytesMode
	infNan    infNanMode
}

// serModeKind is one of the enums of the macro serialization_mode!.
type serModeKind struct {
	name   string
	key    internedString
	values []string // the first is the default
}

var (
	strSerJsonTimedelta = newInterned("ser_json_timedelta")
	strSerJsonBytes     = newInterned("ser_json_bytes")

	timedeltaModes = serModeKind{"TimedeltaMode", strSerJsonTimedelta, []string{"iso8601", "float"}}
	temporalModes  = serModeKind{"TemporalMode", strSerJsonTemporal, []string{"iso8601", "seconds", "milliseconds"}}
	bytesModes     = serModeKind{"BytesMode", strSerJsonBytes, []string{"utf8", "base64", "hex"}}
	infNanModes    = serModeKind{"InfNanMode", strSerJsonInfNan, []string{"null", "constants", "strings"}}
)

// parse is from_str.
func (k *serModeKind) parse(ts *TS, s string) (uint8, bool) {
	for i, v := range k.values {
		if s == v {
			return uint8(i), true
		}
	}
	var expected strings.Builder
	for _, v := range k.values {
		expected.WriteString(v + " or ")
	}
	return 0, raiseSchemaError(ts, "Invalid %s serialization mode: `%s`, expected %s", k.name, s, expected.String())
}

// fromConfig is from_config.
func (k *serModeKind) fromConfig(ts *TS, config Value) (uint8, bool) {
	raw, ok := schemaGet(ts, config, k.key)
	if !ok || raw.IsNULL() {
		return 0, ok
	}
	s, ok := extractStr(ts, raw)
	if !ok {
		return 0, false
	}
	return k.parse(ts, s)
}

func temporalFromConfig(ts *TS, config Value) (temporalMode, bool) {
	m, ok := temporalModes.fromConfig(ts, config)
	return temporalMode(m), ok
}

// timedeltaFromConfig is timedelta_from_config: ser_json_temporal takes
// precedence over ser_json_timedelta.
func timedeltaFromConfig(ts *TS, config Value) (temporalMode, bool) {
	if !config.IsNULL() {
		switch vm.PyDict_Contains(ts, config, strSerJsonTemporal.value(ts)) {
		case 1:
			return temporalFromConfig(ts, config)
		case -1:
			vm.X_PyErr_Clear(ts)
		}
	}
	// float is seconds
	m, ok := timedeltaModes.fromConfig(ts, config)
	return temporalMode(m), ok
}

// serConfigFromConfig is SerializationConfig::from_config.
func serConfigFromConfig(ts *TS, config Value) (c serConfig, ok bool) {
	if c.temporal, ok = temporalFromConfig(ts, config); !ok {
		return c, false
	}
	if c.timedelta, ok = timedeltaFromConfig(ts, config); !ok {
		return c, false
	}
	m, ok := bytesModes.fromConfig(ts, config)
	if !ok {
		return c, false
	}
	c.bytes = bytesMode(m)
	m, ok = infNanModes.fromConfig(ts, config)
	c.infNan = infNanMode(m)
	return c, ok
}

// serConfigFromArgs is SerializationConfig::from_args.
func serConfigFromArgs(ts *TS, timedelta, temporal, bytes, infNan string) (c serConfig, ok bool) {
	m, ok := temporalModes.parse(ts, temporal)
	if !ok {
		return c, false
	}
	c.temporal, c.timedelta = temporalMode(m), temporalMode(m)
	if c.temporal == temporalISO8601 {
		if m, ok = timedeltaModes.parse(ts, timedelta); !ok {
			return c, false
		}
		c.timedelta = temporalMode(m)
	}
	if m, ok = bytesModes.parse(ts, bytes); !ok {
		return c, false
	}
	c.bytes = bytesMode(m)
	m, ok = infNanModes.parse(ts, infNan)
	c.infNan = infNanMode(m)
	return c, ok
}

// text is bytes_to_string.
func (m bytesMode) text(ts *TS, b string) (string, bool) {
	switch m {
	case bytesBase64:
		return base64.URLEncoding.EncodeToString([]byte(b)), true
	case bytesHex:
		return hex.EncodeToString([]byte(b)), true
	}
	if utf8.ValidString(b) {
		return b, true
	}
	pos, length := utf8ErrorAt(b)
	if length == 0 {
		length = len(b) - pos
	}
	args := []Value{vm.PyUnicode_FromString("utf-8"), vm.PyBytes_FromStringAndSize(b), vm.MakeInt(int64(pos)),
		vm.MakeInt(int64(pos + length)), vm.PyUnicode_FromString("invalid utf-8")}
	exc := vm.PyObject_Vectorcall(ts, vm.TypeValue(vm.PyExc_UnicodeDecodeError), args, nil)
	if !exc.IsNULL() {
		vm.PyErr_SetRaisedException(ts, exc)
	}
	return "", false
}

// write is serialize_bytes.
func (m bytesMode) write(w *jsonWriter, b string) bool {
	switch m {
	case bytesBase64:
		w.str(base64.URLEncoding.EncodeToString([]byte(b)))
	case bytesHex:
		w.str(hex.EncodeToString([]byte(b)))
	default:
		if !utf8.ValidString(b) {
			pos, length := utf8ErrorAt(b)
			if length == 0 {
				return w.fail(fmt.Sprintf("incomplete utf-8 byte sequence from index %d", pos))
			}
			return w.fail(fmt.Sprintf("invalid utf-8 sequence of %d bytes from index %d", length, pos))
		}
		w.str(b)
	}
	return true
}

// utf8ErrorAt returns valid_up_to and error_len of the Utf8Error of b, which
// is not valid UTF-8: length is 0 when b ends in the middle of a character.
func utf8ErrorAt(b string) (pos, length int) {
	for {
		r, size := utf8.DecodeRuneInString(b[pos:])
		if r != utf8.RuneError || size != 1 {
			pos += size
			continue
		}
		rest := b[pos:]
		need, lo, hi := 0, byte(0x80), byte(0xbf)
		switch c := rest[0]; {
		case c >= 0xc2 && c <= 0xdf:
			need = 1
		case c >= 0xe0 && c <= 0xef:
			need = 2
			if c == 0xe0 {
				lo = 0xa0
			} else if c == 0xed {
				hi = 0x9f
			}
		case c >= 0xf0 && c <= 0xf4:
			need = 3
			if c == 0xf0 {
				lo = 0x90
			} else if c == 0xf4 {
				hi = 0x8f
			}
		}
		for i := 1; i <= need; i++ {
			if i == len(rest) {
				return pos, 0
			}
			if rest[i] < lo || rest[i] > hi {
				return pos, i
			}
			lo, hi = 0x80, 0xbf
		}
		return pos, 1
	}
}

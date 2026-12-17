#!/usr/bin/env bash
# Regenerate cmd/orochi/default.pgo, the CPU profile with which Go's
# profile-guided optimization builds the orochi command (go build and
# go install use a default.pgo in the main package's directory).
#
# The workload is CPython's tests of common modules and the programs of
# bench/, run by an orochi built without a profile. pyperformance is left
# out, so that docs/benchmarks.md measures the profile on programs it was not
# made from. CPython's sources must be in third_party/cpython-src
# (tools/fetch-cpython.sh).
set -euo pipefail
root=$(cd "$(dirname "$0")/.." && pwd)
lib=$root/third_party/cpython-src/Lib
[ -d "$lib/test" ] || { echo "no $lib/test: run tools/fetch-cpython.sh" >&2; exit 1; }
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
mkdir "$work/prof" "$work/tmp"
# -trimpath keeps the paths of this machine out of the profile's file names.
(cd "$root" && go build -trimpath -pgo=off -o "$work/orochi" ./cmd/orochi)

tests="test_json test_re test_unittest test_dataclasses test_typing test_enum
test_functools test_itertools test_collections test_str test_list test_dict
test_set test_int test_float test_decimal test_datetime test_argparse
test_logging test_pathlib test_textwrap test_difflib test_csv test_statistics
test_fractions test_heapq test_operator test_inspect test_ast test_tokenize
test_email test_html test_htmlparser test_urlparse test_base64 test_struct
test_random test_generators test_coroutines test_contextlib test_copy
test_pprint test_pickle test_xml_etree test_minidom test_string test_bytes
test_math test_sort test_asyncio.test_tasks test_asyncio.test_events
test_asyncio.test_queues test_configparser test_shlex test_glob test_zipfile
test_tarfile test_gzip test_zlib test_hashlib"

# The programs run in a clean environment (the shell's may hold secrets), ten
# minutes at most each.
run() { # profile-name args...
  local name=$1; shift
  /usr/bin/env -i PATH=/usr/bin:/bin HOME="$HOME" TMPDIR="$work/tmp" \
    OROCHI_CPUPROFILE="$work/prof/$name.pprof" \
    perl -e 'alarm shift; exec @ARGV or die' 600 "$work/orochi" "$@" >/dev/null 2>&1 || true
}
for t in $tests; do
  echo "$t"
  (cd "$lib" && run "$t" -m unittest -q "test.$t")
done
for f in "$root"/bench/[0-9]*.py; do
  echo "$(basename "$f")"
  run "bench-$(basename "$f" .py)" "$f"
done
go tool pprof -proto "$work"/prof/*.pprof > "$work/merged.pgo"

# The profile names the executable by its path, in $work: keep only its base
# name. scrub rewrites the absolute paths of the string table of the
# profile (a gzipped profile.proto, whose field 6 is the string table).
mkdir "$work/scrub"
cat > "$work/scrub/main.go" <<'GO'
package main

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"io"
	"os"
	"path"
	"strings"
)

func main() {
	in, err := os.ReadFile(os.Args[1])
	check(err)
	zr, err := gzip.NewReader(bytes.NewReader(in))
	check(err)
	raw, err := io.ReadAll(zr)
	check(err)
	var out []byte
	for len(raw) > 0 {
		start := raw
		key, n := binary.Uvarint(raw)
		if n <= 0 {
			panic("bad field key")
		}
		raw = raw[n:]
		switch key & 7 {
		case 0:
			_, m := binary.Uvarint(raw)
			raw = raw[m:]
		case 1:
			raw = raw[8:]
		case 5:
			raw = raw[4:]
		case 2:
			l, m := binary.Uvarint(raw)
			data := string(raw[m : m+int(l)])
			raw = raw[m+int(l):]
			if key>>3 == 6 && strings.HasPrefix(data, "/") {
				s := path.Base(data)
				out = binary.AppendUvarint(out, key)
				out = binary.AppendUvarint(out, uint64(len(s)))
				out = append(out, s...)
				continue
			}
		default:
			panic("unexpected wire type")
		}
		out = append(out, start[:len(start)-len(raw)]...)
	}
	f, err := os.Create(os.Args[2])
	check(err)
	zw := gzip.NewWriter(f)
	_, err = zw.Write(out)
	check(err)
	check(zw.Close())
	check(f.Close())
}

func check(err error) {
	if err != nil {
		panic(err)
	}
}
GO
(cd "$work/scrub" && go run main.go "$work/merged.pgo" "$root/cmd/orochi/default.pgo")
echo "wrote $root/cmd/orochi/default.pgo"

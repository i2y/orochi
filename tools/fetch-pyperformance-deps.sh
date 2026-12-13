#!/usr/bin/env bash
# Install the third-party packages that pyperformance's benchmarks need, one
# directory per benchmark: third_party/pyperformance/deps/<benchmark>/site,
# which both CPython and orochi get through PYTHONPATH. Wheels only, so no
# package's build code runs here. Each benchmark's requirements.txt pins its
# own packages; pip resolves their dependencies, and installed.txt records
# what was installed. Run tools/fetch-pyperformance.sh first.
set -euo pipefail
root=$(cd "$(dirname "$0")/.." && pwd)
bench=$root/third_party/pyperformance/pyperformance-1.14.0/pyperformance/data-files/benchmarks
dest=$root/third_party/pyperformance/deps
python=${PYTHON:-/opt/homebrew/bin/python3}
mkdir -p "$dest"
for req in "$bench"/bm_*/requirements.txt; do
  name=$(basename "$(dirname "$req")"); name=${name#bm_}
  out=$dest/$name
  if [ -f "$out/installed.txt" ]; then echo "$name: already installed"; continue; fi
  mkdir -p "$out"
  if "$python" -I -m pip install --quiet --disable-pip-version-check --no-input --upgrade \
      --only-binary=:all: --target "$out/site" -r "$req" > "$out/pip.log" 2>&1; then
    (cd "$out/site" && ls -d *.dist-info | sed 's/\.dist-info$//') > "$out/installed.txt"
    echo "$name: installed $(wc -l < "$out/installed.txt" | tr -d ' ') distributions"
  else
    echo "$name: FAILED, see $out/pip.log"
  fi
done

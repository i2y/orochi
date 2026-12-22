#!/bin/sh
# tools/linux/run.sh <tree> <command...>
# Runs a command in the image of tools/linux/Dockerfile, on a copy of the
# source tree <tree>, which is mounted read-only. The image's third_party
# (CPython's sources, bzip2 and xz) is kept. The image is arm64's, or
# x86-64's when OROCHI_LINUX_ARCH=amd64; OROCHI_LINUX_IMAGE names another image
# of the same layout. A volume for each image keeps Go's build cache between
# runs.
#
#   tools/linux/run.sh . go test -timeout 80m ./...
set -e
arch=${OROCHI_LINUX_ARCH:-arm64}
image=${OROCHI_LINUX_IMAGE:-orochi-linuxci:ci315-$arch}
cache=orochi-gocache-$(printf %s "$image" | tr -c 'a-z0-9' '-')
tree=$(cd "$1" && pwd)
shift
exec docker run --rm --platform "linux/$arch" --cpus 4 --memory 10g \
  -v "$tree":/src:ro \
  -v "$cache":/home/runner/.cache/go-build \
  "$image" bash -c '
cd /home/runner/orochi
find . -mindepth 1 -maxdepth 1 ! -name third_party -exec rm -rf {} +
tar -C /src --exclude=./third_party --exclude=./.git --exclude=./.cache \
  --exclude=./stdlib/bytecode/lib-pyc.zip -cf - . | tar -xf -
exec "$@"' bash "$@"

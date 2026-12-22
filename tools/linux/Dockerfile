# The Linux image of `make test-linux` (tools/linux/run.sh): Ubuntu 24.04 with
# Go, a CPython 3.15.3 built from the source tree that the build context
# "cpython" names (the reference of the differential tests, OROCHI_CPYTHON),
# and the sources that the tests read, which tools/fetch-cpython.sh and
# tools/fetch-bzip2-xz.sh fetch. The source tree of orochi is not in the
# image: run.sh copies it in for each run.
#
# CPython is built here and not taken from CI's setup-python, whose build
# lacks _decimal (its build machine had no libmpdec); this build uses the
# bundled libmpdec, as the macOS reference does. It leaves out
# --enable-optimizations and --with-lto, which change speed and not behavior.
#
#   make linux-image
#
# which runs
#
#   docker build --platform linux/arm64 --build-context cpython=third_party/cpython-src \
#     -f tools/linux/Dockerfile -t orochi-linuxci:ci315-arm64 .
#
# --platform linux/amd64 builds the x86-64 image (on Apple silicon, Rosetta
# runs it). Dockerfile.dockerignore keeps the context to the files it copies.
FROM golang:1.27.4 AS go
FROM ubuntu:24.04
ARG TARGETARCH
RUN apt-get update && apt-get install -y --no-install-recommends curl perl ca-certificates xz-utils \
      locales tzdata git libsqlite3-0 libffi8 libreadline8t64 libncursesw6 libgdbm6t64 \
      libgdbm-compat4t64 libuuid1 libbz2-1.0 liblzma5 libssl3t64 libexpat1 zlib1g \
 && locale-gen en_US.UTF-8 && rm -rf /var/lib/apt/lists/*
COPY --from=go /usr/local/go /usr/local/go
# CPython 3.15.3, installed where setup-python puts it (actions/python-versions
# names x86-64 x64). The build tree and the build packages leave the layer.
RUN --mount=type=bind,from=cpython,target=/cpython-src,readonly \
    arch=$([ "$TARGETARCH" = amd64 ] && echo x64 || echo "$TARGETARCH") \
 && prefix="/opt/hostedtoolcache/Python/3.15.3/$arch" \
 && apt-get update && apt-get install -y --no-install-recommends \
      build-essential pkg-config libssl-dev libsqlite3-dev libffi-dev libbz2-dev liblzma-dev \
      zlib1g-dev libreadline-dev libncurses-dev libgdbm-dev libgdbm-compat-dev uuid-dev libzstd-dev libexpat1-dev \
 && mkdir /tmp/build && cd /tmp/build \
 && /cpython-src/configure --prefix="$prefix" --enable-shared --enable-loadable-sqlite-extensions \
      --with-system-libmpdec=no LDFLAGS="-Wl,--rpath=$prefix/lib" > configure.log \
 && make -j"$(nproc)" > make.log 2>&1 && make install > install.log 2>&1 \
 && cd / && rm -rf /tmp/build \
 && ln -s python3.15 "$prefix/bin/python" && ln -s "$prefix" /opt/python \
 && apt-get purge -y --auto-remove build-essential pkg-config libssl-dev libsqlite3-dev libffi-dev \
      libbz2-dev liblzma-dev zlib1g-dev libreadline-dev libncurses-dev libgdbm-dev libgdbm-compat-dev uuid-dev \
      libzstd-dev libexpat1-dev \
 && rm -rf /var/lib/apt/lists/*
ENV PATH=/opt/python/bin:/usr/local/go/bin:$PATH \
    LD_LIBRARY_PATH=/opt/python/lib \
    OROCHI_CPYTHON=/opt/python/bin/python \
    LANG=C.UTF-8
RUN useradd -m runner
USER runner
RUN mkdir -p /home/runner/orochi /home/runner/.cache/go-build
WORKDIR /home/runner/orochi
COPY --chown=runner:runner tools/fetch-cpython.sh tools/fetch-bzip2-xz.sh tools/
RUN tools/fetch-cpython.sh && tools/fetch-bzip2-xz.sh
COPY --chown=runner:runner go.mod go.sum ./
RUN go mod download

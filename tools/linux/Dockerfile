# The Linux image of `make test-linux` (tools/linux/run.sh): Ubuntu 24.04 with
# Go, the CPython 3.15.3 that CI's setup-python installs (the reference of the
# differential tests, OROCHI_CPYTHON), and the sources that the tests read,
# which tools/fetch-cpython.sh and tools/fetch-bzip2-xz.sh fetch. The source
# tree is not in the image: run.sh copies it in for each run.
#
#   docker build --platform linux/arm64 -f tools/linux/Dockerfile -t orochi-linuxci:ci315-arm64 .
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
# setup-python's build of CPython 3.15.3 for Ubuntu 24.04, where setup-python
# puts it (actions/python-versions names x86-64 x64).
RUN arch=$([ "$TARGETARCH" = amd64 ] && echo x64 || echo "$TARGETARCH") \
 && curl -fsSL -o /tmp/py.tgz "https://github.com/actions/python-versions/releases/download/3.15.3-48195386273/python-3.15.3-linux-24.04-$arch.tar.gz" \
 && mkdir -p "/opt/hostedtoolcache/Python/3.15.3/$arch" \
 && tar -C "/opt/hostedtoolcache/Python/3.15.3/$arch" -xzf /tmp/py.tgz && rm /tmp/py.tgz \
 && ln -s python3.15 "/opt/hostedtoolcache/Python/3.15.3/$arch/bin/python" \
 && ln -s "/opt/hostedtoolcache/Python/3.15.3/$arch" /opt/python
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

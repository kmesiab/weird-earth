# Multi-stage image for the weird-earth harness.
#
# mattn/go-sqlite3 and sqlite-vec are cgo, so the binary links glibc.
# The runtime image is distroless/base (glibc + CA certificates), running as
# the non-root user. API keys are never copied into the image; they arrive
# only as environment variables at runtime.

FROM golang:1.27 AS build

RUN apt-get update \
    && apt-get install -y --no-install-recommends gcc libc6-dev libsqlite3-dev \
    && rm -rf /var/lib/apt/lists/*

WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY . .

# CGO stays on. The binary is dynamically linked against glibc, which is what
# distroless/base provides. Symbol stripping does not change that.
ENV CGO_ENABLED=1
RUN go build -trimpath -ldflags="-s -w" -o /out/weird-earth .

# A fresh named volume is seeded from this directory, including ownership,
# so uid 65532 can create memory.db, journal.md, frames, and captains-log.
RUN mkdir -p /out/data && chown 65532:65532 /out/data

# The local captain's log runs `git` in the container. Distroless has no
# package manager, so copy the bookworm git binary, its templates, and the
# two libraries it needs beyond glibc.
FROM debian:bookworm-slim AS git

ARG TARGETARCH

RUN apt-get update \
    && apt-get install -y --no-install-recommends git \
    && rm -rf /var/lib/apt/lists/* \
    && case "$TARGETARCH" in \
         amd64) triplet=x86_64-linux-gnu ;; \
         arm64) triplet=aarch64-linux-gnu ;; \
         *) echo "unsupported arch: $TARGETARCH" >&2; exit 1 ;; \
       esac \
    && mkdir -p /opt/git/rootfs/usr/bin /opt/git/rootfs/usr/lib /opt/git/rootfs/usr/share "/opt/git/rootfs/lib/$triplet" \
    && cp -a /usr/bin/git /opt/git/rootfs/usr/bin/git \
    && cp -a /usr/lib/git-core /opt/git/rootfs/usr/lib/git-core \
    && cp -a /usr/share/git-core /opt/git/rootfs/usr/share/git-core \
    && cp -aL "/usr/lib/$triplet/libpcre2-8.so.0" "/opt/git/rootfs/lib/$triplet/" \
    && cp -aL "/usr/lib/$triplet/libz.so.1" "/opt/git/rootfs/lib/$triplet/"

FROM gcr.io/distroless/base-debian12:nonroot

COPY --from=build /out/weird-earth /weird-earth
COPY --from=build --chown=65532:65532 /out/data /data

COPY --from=git /opt/git/rootfs/ /

USER nonroot

VOLUME /data
EXPOSE 8099

ENTRYPOINT ["/weird-earth"]
# -data is the journal, frames, and local captain's log. -db is the sqlite-vec
# store. Both sit on the /data volume. -hold keeps the dashboard listening
# after the exploration session ends.
CMD ["-http", ":8099", "-db", "/data/memory.db", "-data", "/data", "-hold", "8760h"]

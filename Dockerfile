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

RUN apt-get update \
    && apt-get install -y --no-install-recommends git \
    && rm -rf /var/lib/apt/lists/* \
    && mkdir -p /opt/git/bin /opt/git/lib/x86_64-linux-gnu \
    && cp -a /usr/bin/git /opt/git/bin/git \
    && cp -a /usr/lib/git-core /opt/git/git-core \
    && cp -a /usr/share/git-core /opt/git/share-git-core \
    && cp -aL /usr/lib/x86_64-linux-gnu/libpcre2-8.so.0 /opt/git/lib/x86_64-linux-gnu/libpcre2-8.so.0 \
    && cp -aL /usr/lib/x86_64-linux-gnu/libz.so.1 /opt/git/lib/x86_64-linux-gnu/libz.so.1

FROM gcr.io/distroless/base-debian12:nonroot

COPY --from=build /out/weird-earth /weird-earth
COPY --from=build --chown=65532:65532 /out/data /data

COPY --from=git /opt/git/bin/git /usr/bin/git
COPY --from=git /opt/git/git-core /usr/lib/git-core
COPY --from=git /opt/git/share-git-core /usr/share/git-core
COPY --from=git /opt/git/lib/x86_64-linux-gnu/libpcre2-8.so.0 /lib/x86_64-linux-gnu/libpcre2-8.so.0
COPY --from=git /opt/git/lib/x86_64-linux-gnu/libz.so.1 /lib/x86_64-linux-gnu/libz.so.1

USER nonroot

VOLUME /data
EXPOSE 8099

ENTRYPOINT ["/weird-earth"]
# -data is the journal, frames, and local captain's log. -db is the sqlite-vec
# store. Both sit on the /data volume. -hold keeps the dashboard listening
# after the exploration session ends.
CMD ["-http", ":8099", "-db", "/data/memory.db", "-data", "/data", "-hold", "8760h"]

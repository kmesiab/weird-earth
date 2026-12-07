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
# so uid 65532 can create memory.db, journal.md, and frames.
RUN mkdir -p /out/data && chown 65532:65532 /out/data

FROM gcr.io/distroless/base-debian12:nonroot

COPY --from=build /out/weird-earth /weird-earth
COPY --from=build --chown=65532:65532 /out/data /data

USER nonroot

VOLUME /data
EXPOSE 8099

ENTRYPOINT ["/weird-earth"]
# -data is the journal and frames. -db is the sqlite-vec memory and captain's log
# store. Both sit on the /data volume. -hold keeps the dashboard listening
# after the exploration session ends.
CMD ["-http", ":8099", "-db", "/data/memory.db", "-data", "/data", "-hold", "8760h"]

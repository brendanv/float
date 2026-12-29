# amd64 only: hledger publishes no linux/arm64 binary. On other machines (such
# as Apple Silicon) build with `docker build --platform linux/amd64`.
FROM debian:bookworm-slim AS hledger
ARG TARGETARCH
RUN if [ "$TARGETARCH" != "amd64" ]; then \
      echo "float's image is amd64 only: build with --platform linux/amd64" >&2; exit 1; \
    fi
RUN apt-get update && apt-get install -y --no-install-recommends curl ca-certificates \
    && curl -fsSL https://github.com/simonmichael/hledger/releases/download/2.0/hledger-linux-x64.tar.gz \
       | tar xz -C /usr/local/bin/ \
    && hledger --version

FROM oven/bun:1.3.9-debian AS web-build
WORKDIR /app
COPY web/package.json web/bun.lock ./web/
RUN cd web && bun install --frozen-lockfile
COPY proto/ ./proto/
COPY web/ ./web/
RUN cd web && bunx buf generate --template buf.gen.yaml ../proto \
    && bun run build

FROM golang:1.26.1-bookworm AS go-build
COPY --from=bufbuild/buf:1.66.1 /usr/local/bin/buf /usr/local/bin/buf
WORKDIR /app
COPY go.mod go.sum ./
# Proto plugins are pinned as `tool` deps in go.mod and run via `go tool`
# (see buf.gen.yaml), so go mod download is all buf generate needs.
RUN go mod download
COPY . .
RUN buf generate
COPY --from=web-build /app/internal/webui/dist/ ./internal/webui/dist/
# Stamped into `floatd --version` and the startup log; empty reports "dev".
ARG VERSION=""
RUN CGO_ENABLED=0 go build -trimpath \
    -ldflags="-s -w -X github.com/brendanv/float/internal/version.Version=${VERSION}" \
    -tags webui -o /floatd ./cmd/floatd/

# Both binaries are statically linked, so the runtime needs no distro: this base
# supplies CA certificates, timezone data and /tmp, and has no shell.
FROM gcr.io/distroless/static-debian12
COPY --from=hledger /usr/local/bin/hledger /usr/local/bin/hledger
COPY --from=go-build /floatd /usr/local/bin/floatd
VOLUME /data
EXPOSE 8080
ENTRYPOINT ["floatd"]
CMD ["--data-dir", "/data"]

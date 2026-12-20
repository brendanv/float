FROM debian:bookworm-slim AS hledger
ARG TARGETARCH
RUN apt-get update && apt-get install -y --no-install-recommends curl ca-certificates \
    && HLEDGER_ARCH=$([ "$TARGETARCH" = "arm64" ] && echo arm64 || echo x64) \
    && curl -fsSL "https://github.com/simonmichael/hledger/releases/download/2.0/hledger-linux-${HLEDGER_ARCH}.tar.gz" \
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

FROM debian:bookworm-slim
RUN apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates \
    && rm -rf /var/lib/apt/lists/*
COPY --from=hledger /usr/local/bin/hledger /usr/local/bin/hledger
COPY --from=go-build /floatd /usr/local/bin/floatd
VOLUME /data
EXPOSE 8080 2222
ENTRYPOINT ["floatd"]
CMD ["--data-dir", "/data"]

# syntax=docker/dockerfile:1

# ---------- build ----------
FROM golang:1.24-alpine AS build

WORKDIR /src

COPY . .

# No separate `go mod download` step: without arguments it walks the whole
# module graph (including test-only dependencies of dependencies) and wants
# go.sum entries the build itself never needs. `go build` resolves exactly what
# it needs, and the mount cache below keeps the downloads between builds.

ARG VERSION=dev
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=linux go build \
      -trimpath -ldflags "-s -w -X main.version=${VERSION}" \
      -o /out/daytrack ./cmd/daytrack

# ---------- runtime ----------
FROM alpine:3.20

# ca-certificates for outbound HTTPS (Telegram), tzdata so DAYTRACK_TZ resolves.
RUN apk add --no-cache ca-certificates tzdata wget \
 && addgroup -S daytrack && adduser -S -G daytrack daytrack

COPY --from=build /out/daytrack /usr/local/bin/daytrack

USER daytrack
EXPOSE 8080
ENV DAYTRACK_ADDR=0.0.0.0:8080

HEALTHCHECK --interval=30s --timeout=5s --start-period=20s --retries=3 \
  CMD wget -qO- http://127.0.0.1:8080/healthz >/dev/null || exit 1

ENTRYPOINT ["/usr/local/bin/daytrack"]

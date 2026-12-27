# syntax=docker/dockerfile:1
FROM node:24-bookworm-slim AS web
WORKDIR /src/web
COPY web/package*.json ./
RUN --mount=type=cache,target=/root/.npm npm ci --no-audit --no-fund
COPY web/ ./
RUN npm run build

FROM golang:1.27.5-bookworm AS build
WORKDIR /src
ENV CGO_ENABLED=0 GOMAXPROCS=4
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY guest/*.json guest/
COPY scripts/guest.sh scripts/notices.sh scripts/
RUN sh scripts/guest.sh && chmod 644 guest/* && mkdir -p /rootfs/data /rootfs/tmp && chmod 1777 /rootfs/tmp
COPY internal/ internal/
COPY cmd/ cmd/
COPY gen/ gen/
COPY main.go THIRD-PARTY.md ./
COPY --from=web /src/web/dist web/dist
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    sh scripts/notices.sh && go test -trimpath ./... && go build -trimpath -ldflags='-s -w' -o /out/tinybox . && \
    go build -trimpath -ldflags='-s -w' -o /out/tinyboxctl ./cmd/tinyboxctl

FROM scratch
LABEL org.opencontainers.image.source="https://github.com/ca-x/tinybox"
COPY --from=build --chown=65532:65532 /rootfs/ /
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --from=build /src/guest/ /app/guest/
COPY --from=build /out/tinybox /app/tinybox
COPY --from=build /out/tinyboxctl /usr/local/bin/tinyboxctl
USER 65532:65532
ENV TINYBOX_ADDR=:8080 TINYBOX_DATA=/data TINYBOX_GUEST=/app/guest
VOLUME ["/data"]
EXPOSE 8080
ENTRYPOINT ["/app/tinybox"]

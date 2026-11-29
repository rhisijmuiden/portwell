# syntax=docker/dockerfile:1.7
# Multi-arch Portwell image: docker buildx build --platform linux/amd64,linux/arm64 .

FROM --platform=$BUILDPLATFORM node:22-alpine AS web
WORKDIR /src
COPY brand ./brand
COPY web/package.json web/package-lock.json ./web/
RUN cd web && npm ci
COPY web ./web
RUN cd web && npm run build

FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS build
ARG TARGETOS TARGETARCH
ARG VERSION=0.0.0-dev
ARG COMMIT=unknown
ARG DATE=unknown
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web /src/web/dist ./internal/webui/dist
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath \
      -ldflags "-s -w -X github.com/rhisijmuiden/portwell/internal/version.Version=${VERSION} -X github.com/rhisijmuiden/portwell/internal/version.Commit=${COMMIT} -X github.com/rhisijmuiden/portwell/internal/version.Date=${DATE}" \
      -o /out/portwell ./cmd/portwell \
 && mkdir -p /out/data

FROM gcr.io/distroless/static-debian12:nonroot
LABEL org.opencontainers.image.title="Portwell" \
      org.opencontainers.image.description="Open-source file server: FTP, FTPS, SFTP, SCP, WebDAV and a modern web UI" \
      org.opencontainers.image.source="https://github.com/rhisijmuiden/portwell" \
      org.opencontainers.image.licenses="Apache-2.0"
COPY --from=build /out/portwell /usr/local/bin/portwell
COPY --from=build --chown=65532:65532 /out/data /data
ENV PORTWELL_INSTALL_MODE=docker \
    PORTWELL_DATA_DIR=/data \
    PORTWELL_CONFIG=/data/portwell.yaml
VOLUME ["/data"]
# Web UI + WebDAV, FTP, implicit FTPS, SFTP/SCP, FTP passive range.
EXPOSE 8080 2121 9990 2222 50000-50100
USER nonroot:nonroot
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s CMD ["/usr/local/bin/portwell", "healthcheck"]
ENTRYPOINT ["/usr/local/bin/portwell"]
CMD ["run"]

# syntax=docker/dockerfile:1

# Build stages run on the build machine's architecture and cross-compile,
# so multi-arch builds (amd64 + arm64) don't need emulation.

FROM --platform=$BUILDPLATFORM node:26-alpine@sha256:df75aada7d777a1df91caffb68473c444bd6c9704280d878e6d66b4f638a58d3 AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
RUN npm run build

FROM --platform=$BUILDPLATFORM golang:1.26-alpine@sha256:d34389256c71ba781b9caf896befc399bc5327885fe91de8d3edf449a6c04b2c AS server
ARG TARGETOS TARGETARCH
# Set by CI from the git tag; shown in logs and to Subsonic apps.
ARG VERSION=dev
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ cmd/
COPY internal/ internal/
# Pure Go (tag reading runs TagLib as WebAssembly), so no cgo toolchain is needed.
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags="-s -w -X main.version=${VERSION}" -o /out/fjolka ./cmd/fjolka

FROM alpine:3.24@sha256:f59abe656b692d901e184be3445e084786602108599d2a51d229c0f5a48c71bf AS runtime
# ffmpeg converts formats the browser can't play and lowers the bitrate
# for mobile listening.
# apk upgrade pulls security fixes the base image does not have yet. CI rebuilds this
# stage without cache (no-cache-filters: runtime), so new fixes are always picked up.
RUN apk upgrade --no-cache \
 && apk add --no-cache ca-certificates tzdata ffmpeg \
 && adduser -D -H -u 1000 fjolka \
 && install -d -o fjolka -g fjolka /cache
COPY --from=server /out/fjolka /usr/local/bin/fjolka
COPY --from=web /src/web/dist /app/web
ENV FJOLKA_LISTEN=:8090 \
    FJOLKA_WEB_DIR=/app/web \
    FJOLKA_MUSIC_DIR=/music \
    FJOLKA_DOWNLOADS_DIR=/downloads \
    FJOLKA_CACHE_DIR=/cache
USER fjolka
EXPOSE 8090
HEALTHCHECK --interval=30s --timeout=3s --start-period=30s \
  CMD wget -qO- http://127.0.0.1:8090/api/health >/dev/null || exit 1
ENTRYPOINT ["/usr/local/bin/fjolka"]

FROM --platform=$BUILDPLATFORM node:24-alpine AS dashboard
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN --mount=type=cache,target=/root/.npm npm ci --no-audit --no-fund
COPY web/ ./
RUN npx vite build

FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS build
ARG TARGETOS
ARG TARGETARCH
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY VERSION ./
COPY cmd/ ./cmd/
COPY internal/ ./internal/
COPY --from=dashboard /src/internal/server/web/dist/ ./internal/server/web/dist/
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    app_version=$(tr -d ' \t\r\n' < VERSION) \
    && CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -trimpath -ldflags "-X github.com/micazi/tickify-os/internal/core/config.AppVersion=${app_version}" -o /out/tickify ./cmd/tickify

FROM alpine:3.24
RUN apk add --no-cache ca-certificates tzdata \
    && addgroup -S -g 10001 tickify \
    && adduser -S -D -H -u 10001 -G tickify tickify \
    && mkdir -p /data \
    && chown tickify:tickify /data \
    && chmod 0700 /data
COPY --from=build /out/tickify /usr/local/bin/tickify
ENV HOST=0.0.0.0 PORT=8080 DATA_DIR=/data
USER 10001:10001
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/tickify"]

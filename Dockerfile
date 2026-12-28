# Stage 1: Generate templ Go code (runs natively on build host for fast multi-arch CI)
FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS templ-builder
WORKDIR /app
RUN go install github.com/a-h/templ/cmd/templ@v0.3.1118
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN templ generate

# Stage 2: Build Tailwind CSS (runs natively on build host)
FROM --platform=$BUILDPLATFORM node:22-alpine AS css-builder
WORKDIR /app
COPY package.json ./
RUN npm install
COPY web ./web
COPY internal/web ./internal/web
RUN npm run css:build

# Stage 3: Cross-compile static Go binary + prepare minimal non-root filesystem
FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS go-builder
ARG TARGETOS=linux
ARG TARGETARCH
ARG APP_VERSION=dev
WORKDIR /app
RUN apk add --no-cache ca-certificates tzdata
COPY --from=templ-builder /app ./
COPY --from=css-builder /app/internal/web/static/css/app.css ./internal/web/static/css/app.css
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -trimpath -ldflags="-s -w -X famframe/internal/version.Version=${APP_VERSION}" -o /famframe ./cmd/famframe && \
    mkdir -p /rootfs/etc /rootfs/data/photos && \
    echo "famframe:x:10001:10001:FamFrame:/:/sbin/nologin" > /rootfs/etc/passwd && \
    echo "famframe:x:10001:" > /rootfs/etc/group && \
    chown -R 10001:10001 /rootfs/data

# Stage 4: Distroless/Scratch production runtime (zero shell, zero OS packages, minimal attack surface)
FROM scratch
LABEL org.opencontainers.image.title="FamFrame" \
      org.opencontainers.image.description="Self-hosted Digital Family Wall Planner & Ambient Photo Frame" \
      org.opencontainers.image.source="https://github.com/William-Long-II/FamFrame" \
      org.opencontainers.image.licenses="MIT"
COPY --from=go-builder /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --from=go-builder /usr/share/zoneinfo /usr/share/zoneinfo
COPY --from=go-builder /rootfs/etc/passwd /etc/passwd
COPY --from=go-builder /rootfs/etc/group /etc/group
COPY --from=go-builder --chown=10001:10001 /rootfs/data /data
COPY --from=go-builder /famframe /usr/local/bin/famframe
USER 10001:10001
EXPOSE 8080
VOLUME ["/data/photos"]
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 CMD ["/usr/local/bin/famframe", "-healthcheck"]
ENTRYPOINT ["/usr/local/bin/famframe"]

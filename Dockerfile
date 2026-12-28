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

# Stage 3: Cross-compile static Go binary for TARGETOS/TARGETARCH
FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS go-builder
ARG TARGETOS=linux
ARG TARGETARCH
ARG APP_VERSION=dev
WORKDIR /app
RUN apk add --no-cache ca-certificates tzdata
COPY --from=templ-builder /app ./
COPY --from=css-builder /app/internal/web/static/css/app.css ./internal/web/static/css/app.css
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -trimpath -ldflags="-s -w -X famframe/internal/version.Version=${APP_VERSION}" -o /famframe ./cmd/famframe

# Stage 4: Minimal production runtime (target platform)
FROM alpine:3.21
LABEL org.opencontainers.image.title="FamFrame" \
      org.opencontainers.image.description="Self-hosted Digital Family Wall Planner & Ambient Photo Frame" \
      org.opencontainers.image.source="https://github.com/William-Long-II/FamFrame" \
      org.opencontainers.image.licenses="MIT"
WORKDIR /app
RUN apk add --no-cache ca-certificates tzdata && \
    adduser -D -u 10001 famframe && \
    mkdir -p /data/photos && chown -R famframe:famframe /data
COPY --from=go-builder /famframe /usr/local/bin/famframe
USER famframe
EXPOSE 8080
VOLUME ["/data/photos"]
ENTRYPOINT ["/usr/local/bin/famframe"]

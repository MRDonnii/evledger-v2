# --- Stage 1: Byg TypeScript + React + Tailwind v4 frontend ---
FROM --platform=$BUILDPLATFORM node:22-alpine AS web-build
WORKDIR /src/web
COPY web/package.json web/package-lock.json* ./
RUN npm ci --no-audit --no-fund
COPY web/ ./
RUN npm run build

# --- Stage 2: Byg statisk Go-binærfil med indlejret Web-UI (nul CGO!) ---
FROM --platform=$BUILDPLATFORM golang:alpine AS go-build
ARG TARGETOS=linux
ARG TARGETARCH=amd64
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ ./cmd/
COPY internal/ ./internal/
COPY embed.go ./
COPY --from=web-build /src/web/dist ./web/dist
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w" -o /out/evledger ./cmd/evledger

# --- Stage 3: Minimal, hærdet runtime (~25 MB image) ---
FROM alpine:3.21
RUN apk add --no-cache ca-certificates tzdata tailscale
WORKDIR /app
COPY --from=go-build /out/evledger /usr/local/bin/evledger
COPY assets/default_model3d/ /app/assets/default_model3d/
RUN mkdir -p /data/uploads /data/backups

ENV EVLEDGER_ADDR=":8782" \
    EVLEDGER_OCPP_PORT="8889" \
    EVLEDGER_DATA_DIR="/data" \
    TZ="Europe/Copenhagen"

EXPOSE 8782 8889

LABEL net.unraid.docker.managed="dockerman" \
      net.unraid.docker.webui="http://[IP]:[PORT:8782]/" \
      net.unraid.docker.icon="https://raw.githubusercontent.com/MRDonnii/evledger-server/main/frontend/icon.png"

HEALTHCHECK --interval=30s --timeout=5s --start-period=5s --retries=3 \
  CMD wget -qO- http://127.0.0.1:8782/api/v2/health >/dev/null 2>&1 || exit 1

ENTRYPOINT ["/usr/local/bin/evledger"]

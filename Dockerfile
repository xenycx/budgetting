# syntax=docker/dockerfile:1
# Multi-stage: node (web) → go (binary with embedded SPA) → distroless.

FROM node:24-alpine AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY web/ ./
RUN npm run build

FROM golang:1.27-alpine AS build
WORKDIR /src
ENV CGO_ENABLED=0 GOFLAGS=-trimpath
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web /src/web/dist ./web/dist
RUN go build -ldflags="-s -w" -o /out/server ./cmd/server && mkdir -p /out/secrets

FROM gcr.io/distroless/static-debian12:nonroot
LABEL org.opencontainers.image.title="Budgetting" \
      org.opencontainers.image.description="Bilingual household budgeting app (Go + React)"
COPY --from=build /out/server /server
# Writable by nonroot so APP_SECRETS_DIR=/secrets can generate secrets on first start.
COPY --from=build --chown=65532:65532 /out/secrets /secrets
COPY --from=build /usr/local/go/lib/time/zoneinfo.zip /zoneinfo.zip
ENV ZONEINFO=/zoneinfo.zip APP_ADDR=:8080
EXPOSE 8080
USER nonroot:nonroot
HEALTHCHECK NONE
ENTRYPOINT ["/server"]

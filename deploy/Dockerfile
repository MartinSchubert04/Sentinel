# Compila Sentinel sin Go ni Node en la máquina: la UI con node y los binarios con golang.
#
#   docker build -f deploy/Dockerfile --build-arg VERSION=v0.1.0 --output type=local,dest=bin .
#
# Deja bin/sentinel-linux-amd64 y bin/sentinel-linux-arm64.

FROM node:24-alpine AS web
WORKDIR /web
COPY web/ ./
# Si la UI todavía no existe (sin package.json), el binario sale con la página "UI no compilada".
RUN if [ -f package.json ]; then \
      (if [ -f package-lock.json ]; then npm ci; else npm install; fi) && npm run build; \
    else mkdir -p dist; fi

# Debian (glibc) y no alpine: en amd64 purego (NVML) deja el binario con enlace dinámico y el
# intérprete tiene que ser el de glibc (/lib64/ld-linux-x86-64.so.2), que es el que tienen los servers.
FROM golang:1.27 AS build
ARG VERSION=dev
ENV CGO_ENABLED=0
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web /web/dist ./web/dist
RUN for arch in amd64 arm64; do \
      GOOS=linux GOARCH=$arch go build -trimpath \
        -ldflags "-s -w -X main.version=${VERSION}" \
        -o /out/sentinel-linux-$arch ./cmd/sentinel || exit 1; \
    done

FROM scratch
COPY --from=build /out/ /

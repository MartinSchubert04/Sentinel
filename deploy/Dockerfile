# Compila Sentinel sin Go ni Node en la máquina: la UI con node y los binarios con golang.
#
#   docker build -f deploy/Dockerfile --build-arg VERSION=v0.1.0 --output type=local,dest=bin .
#
# Deja bin/sentinel-linux-amd64, bin/sentinel-linux-arm64, bin/sentinel-windows-amd64.exe y
# bin/SHA256SUMS: son los assets de una release, los que baja `sentinel agent update`.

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
RUN for target in linux/amd64 linux/arm64 windows/amd64; do \
      os=${target%/*} arch=${target#*/} ext=; [ "$os" = windows ] && ext=.exe; \
      GOOS=$os GOARCH=$arch go build -trimpath \
        -ldflags "-s -w -X main.version=${VERSION}" \
        -o /out/sentinel-$os-$arch$ext ./cmd/sentinel || exit 1; \
    done && cd /out && sha256sum sentinel-* > SHA256SUMS

FROM scratch
COPY --from=build /out/ /

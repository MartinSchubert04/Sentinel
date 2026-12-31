#!/bin/sh
# Compila Sentinel con Docker en esta máquina y lo instala como servicio de systemd.
#   sudo sh deploy/install.sh            (desde la raíz del repo)
# Variables: VERSION (por defecto, git describe), DATA (por defecto /mnt/data/sentinel).
set -eu

cd "$(dirname "$0")/.."
[ "$(id -u)" -eq 0 ] || { echo "correlo con sudo" >&2; exit 1; }
command -v docker >/dev/null || { echo "hace falta docker" >&2; exit 1; }

VERSION=${VERSION:-$(git describe --tags --always --dirty 2>/dev/null || echo dev)}
DATA=${DATA:-/mnt/data/sentinel}
case "$(uname -m)" in
  x86_64) ARCH=amd64 ;;
  aarch64 | arm64) ARCH=arm64 ;;
  *) echo "arquitectura no soportada: $(uname -m)" >&2; exit 1 ;;
esac

echo "compilando $VERSION..."
docker build -f deploy/Dockerfile --build-arg VERSION="$VERSION" --output type=local,dest=bin .

# Compila el firmware de las placas a pedido (internal/hosts/builder.go).
docker build -t sentinel-builder deploy/builder

install -m 0755 "bin/sentinel-linux-$ARCH" /usr/local/bin/sentinel
install -d -m 0750 "$DATA"
install -m 0644 deploy/sentinel.service /etc/systemd/system/sentinel.service
if [ "$DATA" != /mnt/data/sentinel ] && [ ! -f /etc/default/sentinel ]; then
  echo "SENTINEL_DATA=$DATA" > /etc/default/sentinel
fi
systemctl daemon-reload
systemctl enable sentinel
systemctl restart sentinel
systemctl --no-pager --lines=5 status sentinel || true
echo "listo: $(/usr/local/bin/sentinel version)"

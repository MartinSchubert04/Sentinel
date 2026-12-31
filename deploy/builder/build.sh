#!/bin/sh
# Variables: REPO, BRANCH, DIR y PIOENV (las últimas tres pueden ir vacías). Deja en /out
# firmware.bin y version.
set -eu

# Con historia pero sin los archivos viejos: `git describe` necesita los tags.
git clone --quiet --filter=blob:none ${BRANCH:+--branch "$BRANCH"} "$REPO" /src
cd "/src/$DIR"
env=$PIOENV
unset PIOENV # PlatformIO usa el mismo nombre
echo "compilando $(git log -1 --format='%h %s')"
pio run ${env:+-e "$env"}

set -- .pio/build/*/firmware.bin
if [ $# -ne 1 ] || [ ! -f "$1" ]; then
  echo "hay más de un firmware (o ninguno): elegí el entorno de PlatformIO" >&2
  exit 1
fi
cp "$1" /out/firmware.bin
git describe --tags --always --dirty > /out/version

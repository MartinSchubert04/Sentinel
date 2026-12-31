# Compila el firmware de una placa desde su repo (internal/hosts/builder.go). Sentinel levanta un
# contenedor por compilación; las plataformas de PlatformIO quedan en el DataDir.
#   docker build -t sentinel-builder deploy/builder
FROM python:3.13-slim
RUN apt-get update && apt-get install -y --no-install-recommends git && rm -rf /var/lib/apt/lists/* \
  && pip install --no-cache-dir platformio==6.1.19
COPY build.sh /build.sh
CMD ["sh", "/build.sh"]

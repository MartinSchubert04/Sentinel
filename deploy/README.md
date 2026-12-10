# Deploy

El server no tiene Go ni Node: todo se compila con Docker.

```sh
sudo sh deploy/install.sh     # compila, instala /usr/local/bin/sentinel y habilita sentinel.service
```

- **Compilar solo los binarios** (linux/amd64 y linux/arm64, sin cgo):
  `docker build -f deploy/Dockerfile --build-arg VERSION=v0.1.0 --output type=local,dest=bin .`
- **Datos:** `/mnt/data/sentinel` (`sentinel.db` y `secrets.json`). Todo lo demás se configura
  desde la UI.
- **Dónde escucha:** `/etc/default/sentinel`, por ejemplo
  `SENTINEL_LISTEN=127.0.0.1:8787,172.17.0.1:8787` (la segunda es la IP de `docker0`, para que
  Home Assistant llegue como `host.docker.internal`; agregá ese nombre en Settings → General →
  Nombres permitidos). Para entrar desde el tailnet: `tailscale serve --bg 8787`.
- **Agentes** (hub, PCs): dar de alta el equipo en Settings → Equipos (muestra el token una sola
  vez) y correr `sentinel agent` en ese equipo.

## Desde consumo-pc

Sentinel usa el mismo puerto y el mismo `/api/live`, así que reemplaza a consumo-pc:

```sh
sudo systemctl stop consumo-pc
sudo sentinel import-consumo --dir /ruta/a/consumo-pc --data /mnt/data/sentinel
sudo systemctl restart sentinel
sudo systemctl disable consumo-pc
```

`import-consumo` trae los enchufes (las `local_key` van a `secrets.json`), el intervalo, la
retención, los nombres permitidos y todo el histórico (`minute`/`hour` → enchufe `server`,
`minute_<id>`/`hour_<id>` → enchufe `<id>`). Se puede correr más de una vez: no duplica nada.

# CLAUDE.md

Sentinel: monitor de la infraestructura de la casa (energía y factura, equipos, apps, Home
Assistant, red, logs). Go + SQLite en el backend, Svelte 5 en la UI embebida. Sucesor de
consumo-pc.

## Dónde está cada decisión

| Pregunta | Archivo |
|---|---|
| Arquitectura, contratos HTTP, protocolo del agente, versiones | `docs/PLAN.md` |
| Cómo se ve la interfaz | `DESIGN.md` |
| Qué hace cada paquete | comentario de cabecera de cada paquete en `internal/` |

## Comandos

```sh
cd web && npm ci && npm run build   # UI → web/dist (la embebe internal/server)
go test ./...
go vet ./...
go build -o sentinel ./cmd/sentinel
cd web && npm run check             # svelte-check
```

Antes de dar algo por terminado: `go vet ./...`, `go test ./...` y `npm run check` sin errores.

## Reglas

- **Repo público: nada personal.** Ni IPs de la LAN o de Tailscale, ni el nombre del tailnet,
  ni MACs, ni tokens, ni facturas (PDF o números del titular, dirección, cuenta). Ejemplos con
  `192.0.2.x`, `example.ts.net`, montos inventados. Los PDFs de prueba quedan fuera del repo
  (los tests que los usan se saltean si no está `SENTINEL_TEST_BILL`).
- **Los módulos no se conocen entre sí**: hablan por `core.Env` (DB, Bus, Settings, Ingest).
  Tablas con prefijo `<modulo>_`, rutas `/api/<modulo>/`, topics `<modulo>.`, settings `<modulo>.`.
- **Todo setting tiene tooltip** (`core.Field.Help`) que dice qué hace, de dónde sale el dato y
  qué pasa al cambiarlo. Las frases de la UI van en castellano rioplatense, literales, sin
  metáforas; las etiquetas cortas usan el término de IT en inglés cuando es el que se usa
  ("Online", "Ack", "Cores"). Criterio y glosario en `DESIGN.md` §1b (Terminología).
- **Todo texto nuevo tiene su inglés**: en la UI va con `tr(...)` y entra en
  `web/src/lib/i18n/en.json`; si sale del server, en `web/src/lib/i18n/api-en.json` (texto
  exacto o formato de fmt). Ver `DESIGN.md` §1b (Inglés).
- **Liviano.** Medir caro solo si alguien mira (`Bus.Subscribers`). El agente del hub tiene
  presupuesto de CPU y RAM (ver `internal/agent`).
- **La base no pasa de `core.db_max_bytes`** (1 GB): todo lo que crece registra un pruner en
  `core.Budget`.
- Comentarios del código en castellano; docs en castellano.

## Versiones: commit, tag y push

Cada fix o feature terminado (tests y check en verde) se publica sin esperar a que lo pidan:
subir la versión, commit, tag y push de `main` y del tag.

- `x.y.Z`: arreglos y retoques. `x.Y.0`: algo nuevo que se puede usar. `X.0.0`: rompe algo
  (preguntar antes).
- La versión vive en `internal/core/version.go` y `web/package.json`.
- Si el cambio toca al agente (`internal/agent`, `internal/sysinfo`, `internal/secfacts`,
  `core/agentproto.go`), `core.AgentVersion` pasa a la versión nueva en el mismo commit. Si no,
  queda como está: los agentes siguen al día sin actualizarse.
- **Commit**: `vX.Y.Z: <resumen>` y en el cuerpo un renglón por cambio (`- ...`), en castellano,
  terminando con la versión. Tag `vX.Y.Z` en ese commit.
- Lo que no es fix ni feature (docs, este archivo) se commitea y pushea sin tag.
- Las ramas de trabajo se integran a `main` con squash, con el mensaje de versión.

## Deploy (server)

El server no tiene Go ni Node: se compila con `deploy/Dockerfile` (`docker build --output`)
y se instala con `deploy/install.sh` como servicio de systemd (`sentinel.service`), datos en
`/mnt/data/sentinel`.

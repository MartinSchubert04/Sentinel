# Sentinel: plan y contratos

Monitor de toda la infraestructura de la casa: energía y factura de luz, equipos (server, hub,
PCs), apps, Home Assistant, red y logs. Sucesor de `consumo-pc`.

## Decisiones

- **Un binario, sin cluster.** `sentinel server` corre en el server (systemd) con la UI
  embebida. `sentinel agent` corre en los demás equipos (hub, PCs Windows) y le manda sus datos.
- **Una base SQLite** (WAL, `modernc.org/sqlite`, sin cgo) en el `DataDir` del server
  (`/mnt/data/sentinel`). **Tope: 1 GB** (setting `core.db_max_bytes`): cada módulo tiene una
  parte y un pruner que borra lo más viejo (ver `core.Budget`). Métricas por minuto pocos días,
  por hora para siempre; logs con retención por espacio.
- **Settings en la base**, editables desde la UI, cada campo con su tooltip (`core.Field.Help`).
  Los secretos (tokens, claves) en `secrets.json` (0600) del DataDir; la UI solo sabe si están.
  Ningún archivo de config a mano salvo el arranque (`--data`, `--listen`).
- **Acceso:** sin login por ahora (pedido explícito). Escucha en 127.0.0.1, la IP de Docker
  (para HA) y se publica por `tailscale serve`. Se mantiene el chequeo del header `Host`
  (setting `core.allowed_hosts`) contra DNS rebinding.
- **Nada personal en el repo**: ni IPs de la LAN o Tailscale, ni el nombre del tailnet (se
  lee en runtime de `tailscale status --json`), ni tokens, ni facturas, ni nombres o
  direcciones. Ejemplos con valores inventados (`192.0.2.x`, `example.ts.net`).
- **UI en castellano**, Svelte 5 + Vite + TS, embebida con `go:embed`. Sin atajos de teclado
  estilo vim (pedido explícito); sí búsqueda/paleta con Ctrl+K.
- Se reemplazan **Beszel, Dozzle, Glances y Dashy** cuando Sentinel cubra todo (v1.0.0).
  Ojo: HA usa la API de Glances (integración glances y sensores REST) y `/api/live` de
  consumo-pc: antes de apagarlos, mover esos sensores a Sentinel.

## Estructura

```
cmd/sentinel/          main: subcomandos server | agent | version
internal/core/         Module, Env, Bus (SSE), Settings, Budget, LogLine — no depende de nada
internal/server/       HTTP (net/http), SSE /api/stream, settings API, budget, registro de módulos, embed de la UI
internal/store/        apertura de SQLite, migraciones, tamaño por tabla (dbstat)
internal/power/        enchufes Tuya, energía por equipo, migración de consumo.db
internal/billing/      facturas (PDF → datos), precios derivados, costo marginal, proyección
internal/hosts/        equipos: el server mismo y los agentes (recibe /api/hosts/push)
internal/sysinfo/      lectura del sistema por OS (Linux /proc /sys, Windows API, NVML, sensores)
internal/agent/        modo agente: mide poco y barato y empuja al server
internal/apps/         apps vivas del server: Docker + servicios + tailscale serve → links
internal/logs/         ingesta (journald, Docker, HA, AdGuard, agentes) + FTS5 + búsqueda   (v0.3)
internal/ha/           Home Assistant por WebSocket                                          (v0.4)
internal/netmap/       red: equipos, tipo, mapa, DNS por equipo, conexiones del server        (v0.5)
web/                   Svelte; `npm run build` deja web/dist, que embebe internal/server
deploy/                Dockerfile de build, sentinel.service, install.sh, ejemplos
```

## Contrato HTTP (todo JSON; errores `{"error": "..."}` con 4xx/5xx)

### core (internal/server)
| Método y ruta | Qué |
|---|---|
| GET `/api/core/info` | `{version, hostname, tailnet: {suffix, host}, modules: [name]}` |
| GET `/api/core/settings` | `{sections: [Section], values: {key: value}, secrets: {key: bool}}` |
| PUT `/api/core/settings` | `{key: value, ...}` → valida contra el Field; 400 con `{errors: {key: msg}}` |
| PUT `/api/core/secret` | `{key, value}` (value vacío borra) |
| GET `/api/core/storage` | `{max_bytes, used_bytes, modules: [{name, share, bytes}]}` |
| GET `/api/stream?topics=a,b` | SSE: cada evento `event: <topic>` + `data: <core.Event>`; keepalive cada 15 s |

### power
| GET `/api/power/devices` | `[{id, name, kind: "plug"|"host", host_id?, state: ok|off|no_response|unconfigured, w}]` |
| GET `/api/power/history?device=&range=24h|7d|30d|12m` | `{range, points: [{t|l, w, cpu_w, gpu_w, kwh, cost}]}` |
| GET `/api/power/summary` | hoy y mes por equipo y total (kWh, costo), proyección del mes |
| topic `power.live` | `{devices: [{id, w, cpu_w?, gpu_w?, state}]}` cada intervalo |

### billing
| GET `/api/billing/bills` | facturas cargadas, de la más nueva a la más vieja |
| POST `/api/billing/parse` | multipart `file` (PDF) → `Bill` sin guardar (para revisar en el formulario) |
| POST `/api/billing/bills` · PUT/DELETE `/api/billing/bills/{id}` | alta, edición, baja |
| GET `/api/billing/tariff` | precios derivados de la última factura: cargo fijo/día, precio kWh con y sin subsidio, kWh subsidiados por día, % impuestos, tasa de alumbrado, **precio marginal final** |
| GET `/api/billing/forecast` | próxima factura estimada (kWh de la casa a la fecha, tramos, total) |

`Bill`: período (desde, hasta, días), kWh, categoría, cargo fijo, tramos de cargo variable
(`[{subsidized: bool, kwh, price_kwh, days}]`), bonificaciones, ajustes, impuestos
(`[{name, pct, amount}]`), tasa de alumbrado, subsidio informado, total, vencimientos.
Sin titular, dirección ni número de cuenta.

### hosts (equipos)
| GET `/api/hosts` | `[{id, name, os, arch, kind: server|agent, online, last_seen, cpu, ram, temp, power_w}]` |
| GET `/api/hosts/{id}` | detalle: CPU (núcleos), RAM desglosada, GPU, discos, red, sensores, procesos, contenedores |
| GET `/api/hosts/{id}/history?range=` | series |
| POST `/api/hosts/push` | ingesta de agentes (ver abajo) |
| topic `hosts.<id>` | resumen en vivo; `hosts.<id>.detail` solo mientras alguien mira ese equipo |

### apps
| GET `/api/apps` | `[{id, name, desc, icon, url, kind: docker|service|process, state, ports, container?, image?}]` |
| PUT `/api/apps/{id}` | override del usuario: name, desc (≤ 5 palabras), icon, url, hidden |

### compat
`GET /api/live` con el formato de consumo-pc (lo leen sensores REST de Home Assistant).

## Protocolo del agente

`POST /api/hosts/push`, `Authorization: Bearer <token del agente>` (se genera al dar de alta
el equipo en Settings → Equipos), cuerpo JSON (gzip si `Content-Encoding: gzip`):

```json
{ "id": "hub", "hostname": "...", "os": "linux", "arch": "arm64", "version": "0.2.0",
  "ts": 1765000000, "metrics": { ...resumen: cpu, ram, temp, red, disco, carga... },
  "detail": { ...solo si el server lo pidió: núcleos, procesos, discos, sensores... },
  "logs": [ core.LogLine ... ] }
```

Respuesta: `{ "interval": 10, "detail": false, "logs": true }`. El server le dice al agente
cada cuánto mandar y si hace falta el detalle (solo cuando alguien mira ese equipo en la UI):
así el agente casi no hace nada la mayor parte del tiempo.

## Versiones

| Versión | Contenido |
|---|---|
| v0.1.0 | Base, UI (estructura, tema, logo), Energía + Facturas, Apps, Equipos (server), Settings |
| v0.2.0 | Agentes (hub, PCs), Docker por equipo |
| v0.3.0 | Logs |
| v0.4.0 | Hogar (Home Assistant) |
| v0.5.0 | Red |
| v0.6.0 | Alertas |
| v1.0.0 | Reemplaza Beszel, Dozzle, Glances y Dashy; CI y releases |

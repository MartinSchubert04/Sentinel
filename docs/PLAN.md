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
| GET `/api/core/info` | `{version, hostname, tailnet: {suffix, host} \| null, modules: [name], ingest_dropped}` (`host` es el nombre completo de Tailscale) |
| GET `/api/core/settings` | `{sections: [Section], values: {key: value}, secrets: {key: bool}}` |
| PUT `/api/core/settings` | `{key: value, ...}` → valida contra el Field; si uno falla no se guarda ninguno: 400 con `{error, errors: {key: msg}}`; si anda, devuelve lo mismo que el GET (valores normalizados) |
| PUT `/api/core/secret` | `{key, value}` (value vacío borra) → `{key, set}` |
| GET `/api/core/storage` | `{max_bytes, used_bytes, file_bytes, modules: [{name, share, bytes}]}` |
| GET `/api/stream?topics=a,b` | SSE: cada evento `event: <topic>` + `data: <core.Event>`; keepalive cada 15 s. Los topics son prefijos; al conectarse llega el último evento de cada topic |

Tipos de campo de Settings: `duration` se guarda en segundos (número; el PUT acepta también
`"10m"`), `bytes` en bytes, `list` como lista de textos.

### power
| GET `/api/power/devices` | `[{id, name, kind: "plug", host_id?, state: ok\|off\|no_response\|unconfigured, w}]` |
| GET `/api/power/history?device=&range=24h\|7d\|30d\|12m` | `{range, device, points: [{t\|l, w, cpu_w, gpu_w, kwh, cost}]}`: `t` epoch en segundos (24h cada 10 min, 7d cada hora), `l` `AAAA-MM-DD` (30d) o `AAAA-MM` (12m); `cost` null sin facturas |
| GET `/api/power/summary` | `{today: {total: {kwh, cost}, devices: [{id, name, kwh, cost}]}, month: {...}, forecast: {kwh, cost}, days_measured}` |
| GET/POST `/api/power/plugs` · PUT/DELETE `/api/power/plugs/{id}` | enchufes: `[{id, name, device_id, ip, version: 3.4\|3.5, host_id?, has_key, state, w}]`; alta y edición con `local_key` (vacía al editar = no cambiarla) |
| topic `power.live` | `{devices: [{id, name, host_id?, w, cpu_w?, gpu_w?, state}], total_w}` cada intervalo |

### billing
| GET `/api/billing/bills` | `[Bill]`, de la más nueva a la más vieja |
| POST `/api/billing/parse` | multipart `file` (PDF) → `{provider, bill, warnings, confidence: {campo: 0..1}}` sin guardar |
| POST `/api/billing/bills` · GET/PUT `/api/billing/bills/{id}` | `{bill, warnings}` (409 si ya hay una del mismo período) |
| DELETE `/api/billing/bills/{id}` | 204 |
| GET `/api/billing/tariff` | precios de la última factura (`kwh_subsidized`/`kwh_unsubsidized` `{last, avg}`, `fixed_day`, `tax_pct`, `public_lighting`...), `subsidy_cap`, `marginal: {kind, price, final, reason}`, `changes` contra la anterior e `history`; 404 sin facturas |
| GET `/api/billing/forecast` | período en curso (`from`, `to`, `elapsed_days`), `kwh_to_date`, `kwh_projected`, `subsidy: {cap_kwh, kwh_left, passed, will_pass, cap_date}`, `lines` (fijo, variable con y sin subsidio, impuestos, alumbrado, total), `marginal`, `notes`; 404 sin facturas |
| topic `billing.changed` | `{id, action: create\|update\|delete}` |

`Bill` (`internal/billing/model.go`): período (`from`, `to`, `days`), `kwh`, lecturas, `fixed`
(`{amount, divisor, tramos: [{days, price_month}]}`), `variable` (`[{subsidized, kwh,
price_kwh, days}]`) y sus subtotales, `bonuses`, `electric_total`, `taxes` (`[{name, pct,
amount}]`), `adjustments`, `previous_balance`, `subtotal`, `public_lighting`,
`subsidy_informed`, `total`, `due_dates`. Sin titular, dirección ni número de cuenta.

### hosts (equipos)
| GET `/api/hosts` | `[{id, name, hostname, os, arch, version, kind: server\|agent, online, last_seen, interval, cpu, ram, temp, power_w, metrics: HostMetrics}]` |
| GET `/api/hosts/{id}` | `{host: <resumen>, detail: HostDetail \| null, detail_ts}` (el último detalle que llegó) |
| GET `/api/hosts/{id}/history?range=1h\|24h\|7d\|30d` | `{range, points: [{t, cpu, load1, ram_used, ram_total, swap_used, temp, net_rx, net_tx, disk_used, disk_total, cpu_w, gpu_w, gpu_util, gpu_temp, containers, fan_rpm}]}` |
| GET/POST `/api/hosts/agents` · DELETE `/api/hosts/agents/{id}` | agentes `[{id, name, created, last_seen}]`; el alta (`{id, name}`) devuelve además `token`, una sola vez |
| POST `/api/hosts/push` | ingesta de agentes (ver abajo) |
| topic `hosts.live.<id>` | el resumen, en cada push |
| topic `hosts.detail.<id>` | `HostDetail`; el server se lo pide al agente solo si hay alguien suscripto a ese topic (`Bus.Subscribers`) |

### apps
| GET `/api/apps[?all=1]` | `[{id, name, desc, icon (URL o null), url ("" = solo local), kind: docker\|service\|process, web, state: running\|stopped\|restarting\|unhealthy, since, uptime, cpu, ram, ports: [{port, proto, scope, web, url?}], container?, image?, project?, unit?, hidden, override?, auto: {name, desc, url}}]`; sin `all` no vienen las ocultas (ni, según Settings, las paradas o sin web) |
| PUT `/api/apps/{id}` | override del usuario: name, desc (≤ 5 palabras), icon (slug de dashboard-icons o URL), url, hidden → la app; 400 con `{error, errors}` |
| POST `/api/apps/refresh` · GET `/api/apps/icon/{id}` | revisar ya · el logo |
| topic `apps.list` · `apps.stats` | la lista visible cuando cambia · `[{id, cpu, ram, uptime}]` mientras alguien mira |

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

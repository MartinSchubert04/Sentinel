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
- Desde v1.0.0 Sentinel reemplaza a **Beszel** (equipos), **Dozzle** (logs), **Glances**
  (recursos del server, también para HA) y **Dashy** (apps).
  HA usaba la integración Glances y `/api/live` de consumo-pc: `/api/live` sigue (compat) y
  la integración Glances se reemplaza por el package de HA que arma Sentinel (ver "Home
  Assistant: sensores de un equipo"), con los mismos entity_id.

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
internal/logs/         ingesta (journald y Docker de cada equipo, Sentinel) + FTS5 + búsqueda (v0.3)
internal/home/         Hogar: Home Assistant por WebSocket, solo lectura                     (v0.4)
internal/alerts/       alertas: reglas sobre los topics de los otros módulos, avisos (HA, ntfy, webhook, WhatsApp, Telegram)
internal/netmap/       Red (módulo net): inventario de equipos, tipo, mapa, DNS por equipo, conexiones del server (v0.5)
internal/security/     Seguridad: chequeos de solo lectura → hallazgos (score, accept, resolved)
internal/secfacts/     lo que lee Seguridad de un equipo (Linux, Windows, Docker); lo usan el server y el agente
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
| GET `/api/stream?topics=a,b` | SSE: cada evento `event: <topic>` + `data: <core.Event>`; keepalive cada 15 s. Los topics son prefijos que cortan en un `.` (`hosts.live` y `hosts.live.` valen para `hosts.live.hub`; `hosts.live.hu` no); sin topics llega todo. Al conectarse llega el último evento de cada topic |

Tipos de campo de Settings: `duration` se guarda en segundos (número; el PUT acepta también
`"10m"`), `bytes` en bytes, `list` como lista de textos.

### power
| GET `/api/power/devices` | `[{id, name, kind: "plug", host_id?, state: ok\|off\|no_response\|unconfigured, w}]` |
| GET `/api/power/history?device=&range=15m\|24h\|7d\|30d\|12m[&view=power]` | `{range, device, points: [{t\|l, w, cpu_w, gpu_w, kwh, cost}]}`: `t` epoch en segundos (15m cada minuto, para arrancar el gráfico en vivo; 24h cada 10 min, 7d cada hora), `l` `AAAA-MM-DD` (30d) o `AAAA-MM` (12m); `w`, `cpu_w` y `gpu_w` son promedios (en 12m, de los días medidos del mes); `cost` null sin facturas Con `view=power` (para el gráfico de líneas) siempre devuelve `t`: 30d cada 2 h y 12m por día local, de `power_hour`, con `w`, `cpu_w` y `gpu_w` promedio de las horas medidas y `w_max` (la hora más alta); en 15m, 24h y 7d es igual que sin `view` |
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
| topic `billing.subsidy` | `{from, to, kwh_to_date, kwh_projected, subsidy}` (lo mismo que el forecast), cada vez que se recalcula el costo marginal |

`Bill` (`internal/billing/model.go`): período (`from`, `to`, `days`), `kwh`, lecturas, `fixed`
(`{amount, divisor, tramos: [{days, price_month}]}`), `variable` (`[{subsidized, kwh,
price_kwh, days}]`) y sus subtotales, `bonuses`, `electric_total`, `taxes` (`[{name, pct,
amount}]`), `adjustments`, `previous_balance`, `subtotal`, `public_lighting`,
`subsidy_informed`, `total`, `due_dates`. Sin titular, dirección ni número de cuenta.

### hosts (equipos)
| GET `/api/hosts` | `[{id, name, hostname, os, arch, version, kind: server\|agent\|device, online, last_seen, interval, cpu, ram, temp, power_w, addr, metrics: HostMetrics, self_update: bool\|null, latest?, required?, update?: {version, state: updating\|done\|failed, error?, requested, finished?}}]` (`latest`, `required` y `update` solo en los agentes; ver "Auto-update del agente") |
| GET `/api/hosts/{id}` | `{host: <resumen>, detail: HostDetail \| null, detail_ts, temp_warn}` (el último detalle que llegó; `temp_warn` es el setting `hosts.temp_warn`) |
| GET `/api/hosts/{id}/history?range=1h\|24h\|7d\|30d\|12m` | `{range, points: [{t, w, cpu, load1, ram_used, ram_total, swap_used, temp, net_rx, net_tx, disk_used, disk_total, cpu_w, gpu_w, gpu_util, gpu_temp, containers, fan_rpm}]}`: un punto por minuto (1h), 10 min (24h), hora (7d), 6 h (30d) o día (12m). `w` es la potencia del enchufe asociado al equipo (`core.Hooks.HostPower`; null sin enchufe); `cpu_w` y `gpu_w` se completan con lo del enchufe donde el equipo no los tiene |
| GET/POST `/api/hosts/agents` · DELETE `/api/hosts/agents/{id}` | agentes `[{id, name, created, last_seen}]`; el alta (`{id, name}`) devuelve además `token`, una sola vez |
| POST `/api/hosts/push` | ingesta de agentes (ver abajo) |
| POST `/api/hosts/{id}/agent-update` | pide actualizar el agente a la última versión: 202 con el resumen (`update.state: updating`; si ya había uno corriendo, el mismo). 400 para `server`, 404 si no existe, 409 si está offline, si no tiene auto-update (`self_update` false o null: el mensaje trae el comando manual) o si ya está en la última |
| POST `/api/hosts/agents` con `kind: "device"` | alta de una placa: devuelve `token` y `device_url`; 400 si falta `hosts.device_listen` |
| GET `/api/hosts/{id}/firmware` | `{items: [{id, version, source: upload\|build, size, created}], repo: {url, branch, dir, env} \| null, build: Build \| null, install: Install \| null}` (solo placas) |
| POST `/api/hosts/{id}/firmware[?install=1]` | sube un `firmware.bin` (cuerpo crudo, versión en `X-Firmware-Version`); con `install=1` además lo instala. Se rechaza si está dañado, es de otro chip, no entra o no incluye sentinel-esp |
| POST `/api/hosts/{id}/firmware/{fw}/install` | pide instalar uno guardado: 202 con el resumen (`update.firmware`) |
| PUT `/api/hosts/{id}/repo` · POST `/api/hosts/{id}/build` | repo público de GitHub de la placa y compilarlo en un contenedor (`sentinel-builder`), de a uno |
| topic `hosts.build.<id>` | Build `{state: building\|done\|failed, started, finished, error, firmware, log: []}` |
| topic `hosts.install.<id>` | Install, el paso a paso de la última instalación en una placa: `{state: updating\|done\|failed, firmware, version, started, finished, error, log: [{ts, level, msg, device}]}` (`device`: la línea la escribió la placa; las demás, el server). Solo en memoria |
| topic `hosts.agent_update` | `{id, name, version, state, error}` en cada cambio de un pedido (también va al log de Sentinel; los fallos como error) |
| topic `hosts.live.<id>` | el resumen, en cada push |
| topic `hosts.removed` | `{id}` al borrar un agente (y se olvida su `hosts.live.<id>`) |
| topic `hosts.detail.<id>` | `HostDetail`; el server se lo pide al agente solo si hay alguien suscripto a ese topic por nombre o por un prefijo de segmento (`Bus.Subscribers`; un stream sin topics no cuenta) o si Home Assistant leyó el equipo hace poco (ver abajo) |
| GET `/api/hosts/{id}/ha[?fan=<sensor>]` | JSON chato para sensores REST de HA (ver abajo); 404 si el equipo no existe |
| GET `/api/hosts/{id}/ha-package.yaml?prefix=&url=&scan=&tariff=` | package de HA (`text/yaml`) con los sensores REST de ese equipo y, salvo `tariff=0`, los de la tarifa |

#### Home Assistant: sensores de un equipo

Reemplaza a la integración Glances de HA. `GET /api/hosts/{id}/ha`:

```json
{ "id": "server", "name": "...", "os": "linux", "online": true, "ts": 1765000000, "detail_ts": 1765000000,
  "cpu": 12.3, "load1": 0.68, "ram": 25, "swap": 0, "uptime_since": "2025-12-06T05:46:40Z",
  "cpu_temp": 50, "fan_rpm": 1100,
  "gpu": { "name": "...", "util": 7, "mem": 25, "temp": 45, "w": 21.4 },
  "disks": { "/": 25, "/mnt/data": 33.3 }, "ifaces": { "eth0": { "rx": 8, "tx": 2 } },
  "sensors": { "nvme Composite": 41 }, "fans": { "it8720 fan1": 1100 } }
```

`cpu`, `ram`, `swap` y `disks` en %; `ifaces` en Mbit/s (las unidades con que HA mostraba y
guardaba los de Glances); `sensors` son las temperaturas (°C) y `fans` los ventiladores (rpm)
del detalle, con el nombre que les da sysinfo (`<chip de hwmon> <etiqueta>` en Linux).
`fan_rpm` es el ventilador del resumen, o el de `?fan=<nombre>`. `uptime_since` es la hora de
arranque (ISO, UTC), fija mientras no cambie más de un minuto (si no, HA la vería cambiar en
cada lectura). Lo que el equipo no tiene es `null`; desconectado, todo `null` y los mapas
vacíos; `load1` es `null` en Windows.

**El detalle con HA.** Discos por montaje, interfaces y sensores salen del detalle. Cada
pedido a `/ha` (o al package) deja al equipo "mirado por HA" por `hosts.ha_hold` (120 s; el
doble del `scan_interval`): mientras tanto se le pide el detalle al agente cuando el último
tiene 25 s o más, sin bajar su intervalo (una pestaña abierta lo baja a 3 s). El endpoint
devuelve el último detalle que llegó si tiene hasta `hosts.ha_hold` de antigüedad; la primera
lectura después de un rato sin HA trae los mapas vacíos (salvo `/`, que sale del resumen).

**El package.** `ha-package.yaml` arma un bloque `rest:` con `resource` a `/ha` y
`scan_interval` (`scan`, 30 s por defecto, 10–3600) y un sensor por dato, con `name`,
`unique_id` estable (`sentinel_<id>_<dato>`), unidad, `device_class` y `state_class`, y
`value_template` terminado en `| default(none)` (un dato que falta queda sin valor, no en 0).
Al lado de cada nombre va comentado el entity_id que le da HA (`sensor.<slug del nombre>`).
Si el equipo no tiene detalle todavía, espera hasta 15 s a que llegue; si no llega, sale sin
discos, interfaces ni sensores y con un aviso arriba. `url` es la dirección con que HA llega a
Sentinel (por defecto, la del pedido); `prefix` va adelante de cada nombre (por defecto, el
nombre del equipo). Los nombres son los de la integración Glances (HA 2026.11, `glances_api`
0.10), así con `prefix` igual al host que tenía Glances los entity_id no cambian:

| Dato | Nombre (`<prefix> ...`) | Unidad | device_class | state_class |
|---|---|---|---|---|
| `cpu` | `CPU usage` | % | | measurement |
| `load1` | `CPU load` | | | measurement |
| `ram` | `Memory usage` | % | | measurement |
| `swap` | `Swap usage` | % | | measurement |
| `uptime_since` | `Uptime` | | timestamp | |
| `disks[m]` | `<m> disk usage` (el de `/` da `..._disk_usage`) | % | | measurement |
| `ifaces[i].rx`, `.tx` | `<i> RX`, `<i> TX` | Mbit/s | data_rate | measurement |
| `sensors[s]` | `<etiqueta> temperature` | °C | temperature | measurement |
| `fans[s]` | `<etiqueta> fan speed` | rpm | | measurement |
| `gpu.util`, `.mem`, `.temp` | `<modelo> (GPU nvidia0) processor usage`, `memory usage`, `temperature` | %, %, °C | —, —, temperature | measurement |
| `gpu.w` | `<modelo> (GPU nvidia0) power` (Glances no lo tenía) | W | power | measurement |
| `cpu_temp`, `fan_rpm` | `CPU temperature`, `Fan speed`: solo si el detalle no trae temperaturas o ventiladores | °C, rpm | temperature, — | measurement |

La etiqueta de un sensor sigue a Glances: en Linux, la de hwmon sin el chip (`nvme Composite`
→ `Composite`); sin etiqueta, `<chip> <n>` con n desde 0 dentro del chip (`acpitz temp1` →
`acpitz 0`); una etiqueta repetida suma ` <n>`. En Windows, el nombre tal cual. Las
interfaces `veth*`, `br-*`, `docker*` y `lo` no van al package (cambian con los contenedores).

Diferencias con Glances: `CPU load` de Glances era la carga de 15 minutos y acá es la de 1;
la red, Glances la daba en B/s con Mbit/s como unidad sugerida (la que quedaba en HA): el
sensor REST no tiene unidad sugerida y la manda directo en Mbit/s.

**Tarifa** (`core.Hooks.HAExtra`, lo registra billing): dos bloques más, cada 900 s, contra
`/api/billing/tariff` (`Sentinel precio del kWh`: `marginal.final`, `<moneda>/kWh`, sin
device_class, measurement; `Sentinel impuestos de la factura`: `tax_pct`, %, measurement) y
`/api/billing/forecast` (`Sentinel factura proyectada`: `lines.total`, `<moneda>`, monetary,
total: HA no admite otra state_class para monetary). Sin facturas responden 404 y los sensores
quedan sin valor. Van una sola vez: en el package de un segundo equipo, `tariff=0`.

**Pasos en HA** (también en Settings → Hosts → Usar en Home Assistant): copiar el YAML a
`config/packages/sentinel_<id>.yaml` (con `homeassistant: packages: !include_dir_named
packages` en `configuration.yaml`), quitar la integración Glances de ese equipo (libera los
entity_id) y reiniciar HA. La dirección de `url` tiene que estar en `core.allowed_hosts`.

### apps
| GET `/api/apps[?all=1]` | `[{id, name, desc, icon (URL o null), url ("" = solo local), kind: docker\|service\|process, web, state: running\|stopped\|restarting\|unhealthy, since, uptime, cpu, ram, ports: [{port, proto, scope, web, url?}], container?, image?, project?, unit?, hidden, override?, auto: {name, desc, url}}]`; sin `all` no vienen las ocultas (ni, según Settings, las paradas o sin web) |
| PUT `/api/apps/{id}` | override del usuario: name, desc (≤ 5 palabras), icon (slug de dashboard-icons o URL), url, hidden → la app; 400 con `{error, errors}` |
| POST `/api/apps/refresh` · GET `/api/apps/icon/{id}` | revisar ya · el logo |
| topic `apps.list` · `apps.stats` | la lista visible cuando cambia · `[{id, cpu, ram, uptime}]` mientras alguien mira |
| topic `apps.states` | `[{id, name, kind, state, parts?: [{name, state}]}]` de todas (también las ocultas), solo cuando cambia algún estado; `parts` si la app tiene más de un contenedor o servicio |

### home (Hogar: Home Assistant, solo lectura)
| GET `/api/home/status` | `{configured, state: unconfigured\|connecting\|connected\|auth_invalid\|error, error?, url, ha_version?, location?, user?: {name, is_admin, is_owner}, since, retry_at?, last_data?, mode: subscribe_entities\|state_changed, missing: [{command, what, reason: unauthorized\|unknown_command\|error, error, admin}], caps: {areas, devices, registry, integrations, history}, entities, tracked}` |
| GET `/api/home/areas` | `[{id, name, floor?, devices, entities}]` (vacío sin permiso de áreas) |
| GET `/api/home/devices?area=&q=` | `[{id, name, manufacturer?, model?, area_id?, integration?, service?, entities, unavailable}]` (cuántas entidades y cuántas no disponibles) |
| GET `/api/home/entities?area=&domain=&device_class=&device=&q=&hidden=1` | `[Entity]`: `{id, name, domain, state, num?, unit?, device_class?, state_class?, category?, area_id?, device_id?, integration?, tracked?, hidden?, last_changed, last_updated}` (epoch ms); `area=-` = sin área; sin `hidden=1` no vienen las ocultas |
| GET `/api/home/entity/{id}?range=24h\|7d[&history=0]` | `{entity: Entity + attributes, device?, area?, history: {range, source: sentinel\|ha, step, numeric, points: [{t, v, lo, hi}], states: [{t, s}], error?}}`; 404 si no existe |
| GET `/api/home/summary` | `{status, entities, hidden, devices, areas, lights, lights_on, low_battery, out_of_range (con `rule`), problems, stale, unavailable: [{domain, name, unavailable, unknown, total, since, entities}], unavailable_count, integrations_failed: [{domain, name, title, state, reason?}], integrations: {dominio: nombre}, recent, last_event, battery_low, stale_hours}` |
| topic `home.status` | Status, cuando cambia la conexión |
| topic `home.health` | `{configured, state, since, error?, unavailable: [{id, name, integration?, since}], low_battery: [{id, name, num, since}], integrations_failed: [{domain, name, title, state, reason?}], battery_low}`, cada 30 s y solo si cambió, solo si alguien escucha (tope 500 por lista) |
| topic `home.states` | `{changed: [Entity], removed: [id]}`, juntados cada 300 ms, solo si alguien escucha |
| topic `home.entity.<id>` | la entidad con atributos, en cada cambio, solo si alguien escucha |
| topic `home.trackers` | `[{id, name, state, ip?, mac?, host_name?, source_type?, attrs?, changed}]`: los `device_tracker` con IP o MAC (los clientes de la integración del router), solo si alguien escucha y solo cuando cambia alguno. Lo escucha el módulo net; a home no le agrega trabajo porque los estados ya están en memoria |

Comandos de HA que usa (ninguno pide administrador): `get_config`, `auth/current_user`,
`config/{area,floor,device,entity}_registry/list`, `entity/source`, `config_entries/get`,
`manifest/list`, `subscribe_entities` (o `subscribe_events` de `state_changed` + `get_states`),
`subscribe_events` de `*_registry_updated` y `history/history_during_period`. Si alguno
falla, va a `missing` y se sigue sin eso. La única acción es `call_service` de `notify.*`, para
los avisos de Alertas (`core.Hooks.HomeNotify`); `get_services` lista esos servicios. Historia propia (tablas `home_minute`, `home_hour`)
solo de sensores numéricos seguidos (`home.track_classes`, `home.track`, tope 300); el resto
se le pide a HA al abrir el panel.

### net (Red, `internal/netmap`)
| Método y ruta | Qué |
|---|---|
| GET `/api/net/status` | `{subnet, subnet_auto, iface, gateway, root, devices, online, sources: [{id: neigh\|nmap\|ha\|adguard\|tailscale\|sentinel\|conntrack, label, ok, count, detail?, last_at?}], scan: {available, enabled, every, running, last_at, last_found, last_took_ms, next_at, error?}, oui: {state: ready\|downloading\|missing\|error, source: ieee\|nmap, entries, error?}, adguard: {configured, state: unconfigured\|ok\|auth_invalid\|error, error?, url, version?, last_at?}}` |
| GET `/api/net/devices` | `[Device]`: `{id, name, auto_name, name_from, kind, auto_kind, kind_why, mac?, macs, random_mac?, ip?, ips, vendor?, hostname?, net: lan\|tailscale, online, first_seen, last_seen, sources, gateway?, self?, host_id?, tailscale?: {id, host_name, dns_name, os, ips, online, exit_node, exit_node_option, rx_bytes, tx_bytes, relay, direct, last_seen}, ha?: {entity_id, name, state, source_type, attrs}, ports: [{port, proto, service}], ports_at?, override?: {name, kind}, dns?: {queries, blocked}}` (`dns`: últimas 24 h; `macs`: la principal y las de otras interfaces del mismo equipo; `last_seen` 0 = ninguna fuente lo vio) |
| GET `/api/net/device/{id}` | `{device, presence: [{t, online: 0..1}] (7 días por hora), dns_hours: [{t, queries, blocked}] (24 h), queries: [Query], top_domains, top_blocked: [{domain, n}], dns_error?, dns_from?, conns: [Conn]}` (las consultas, de lo ya leído del registro de AdGuard; `dns_from` si cubre menos de 24 h); 404 si no existe |
| PUT `/api/net/device/{id}` | `{name, kind}` (vacío = automático) → Device; 400 con `{error, errors}` |
| POST `/api/net/device/{id}/scan` | escaneo de puertos a pedido (`nmap -Pn -T4 -F --open`, hasta 2 min) → Device; 409 si ya hay uno, 503 sin nmap |
| POST `/api/net/scan` | escanear la LAN ya (`nmap -sn`) → Status (202) |
| GET `/api/net/connections` | `ConnSnapshot` suelto (sin velocidades): `{ts, available, error?, acct, total, max, conns: [Conn] (300), flows: [Flow] (40), by_proto}` |
| GET `/api/net/dns?device=` | `{adguard, period, queries, blocked, from?, hours_from: adguard\|sentinel, top_domains, top_blocked, top_clients: [{ip, name, device_id, n}], hours: [{t, queries, blocked}] (24 h), recent: [Query] (100), error?}`. Toda la red: `queries`, `blocked` y `hours` de las últimas 24 h salen de `/control/stats` (cacheado 1 min; serie por hora si AdGuard la da), los top también (`period` dice qué cubren). Con `device`: lo que Sentinel leyó del registro (`net_dns_hour` y las últimas 5000 consultas en memoria). `from` si cubre menos de 24 h |
| GET `/api/net/map` | `{nodes: [{id, kind, name, device_id?, online, ip?, group: internet\|lan\|server\|tailnet, project?, service?}], edges: [{from, to, kind: uplink\|lan\|wifi\|wired\|container\|tailnet, label?}]}` |
| topic `net.devices` | `[Device]` en cada vuelta del inventario (30 s), solo si alguien escucha |
| topic `net.conns` | `ConnSnapshot` cada 3 s con `rate` (bytes/s desde la lectura anterior); nf_conntrack se lee solo mientras alguien escucha |
| topic `net.status` | Status, cuando cambia |

`Conn`: `{proto, state, src, dst: Endpoint, bytes_out, bytes_in, pkts_out, pkts_in, rate (null en la primera lectura o sin cuentas), nat, assured, unreplied}`; `Endpoint`: `{ip, port, kind: device\|server\|container\|process\|internet\|other, device_id?, name?, name_from?: adguard\|dns}`. `Flow`: `{src, dst, conns, bytes, rate}` (origen → destino agrupados; el destino de internet por nombre). `Query`: `{t, domain, type, client, device_id?, blocked, reason, answer?, ms, cached?}`.

Fuentes del inventario (cada 30 s): `ip -j neigh` (o /proc/net/arp) de la interfaz principal, `nmap -sn`
de la subred (cada `net.scan_every`, apagable; nunca puertos automáticos), `home.trackers`, clientes
y registro de consultas de AdGuard (cada `net.dns_every`, 60 s, desde el último leído y cortando ahí; sumado por hora y equipo),
`tailscale status --json` y `hosts.live.<id>`. Identidad: la MAC; lo que trae solo IP se une por la
IP vista en la vuelta (o cualquier IP guardada del equipo, también la del tailnet) y si no por el nombre del equipo (un peer de Tailscale con el mismo hostname es
el mismo equipo). Otra MAC con el mismo nombre (sin importar mayúsculas) que un host de Sentinel, o que otro equipo
con la misma IP, es otra interfaz de ese equipo (`macs`, `ips`), no un equipo aparte. Fabricante: `oui.csv` de la IEEE bajado a `DataDir/net/` (cada 90 días; sin
internet, `nmap-mac-prefixes`). En línea: alguna señal en `net.offline_after` (ARP REACHABLE, router
en HA "home", consulta DNS, escaneo, agente). `last_seen` además toma pistas que no dicen que esté ahora: el
`last_changed` del device_tracker en not_home y el último visto de Tailscale y del agente. Tablas: `net_devices`, `net_overrides`,
`net_presence` (franjas de 10 min), `net_dns_hour`, `net_meta`; poda a `net.history_days` y por
`core.Budget` (3 %). El tráfico por equipo de la LAN no se ve sin el router: solo lo que pasa por el
server.

### logs
| Método y ruta | Qué |
|---|---|
| GET `/api/logs/search?q=&from=&to=&limit=&before=` | `{lines: [Line], next, total, approx, took_ms, from, to, tail}`: de la más nueva a la más vieja, `limit` 200 (hasta 1000); `next` es el cursor para `before` (null si no hay más); `tail` es el topic en vivo de esa búsqueda |
| GET `/api/logs/histogram?q=&from=&to=&tz=` | `{from, to, step, levels, points: [{t, n: [6 números] \| null}], approx, took_ms}`: cantidad por intervalo y nivel (en el orden de `levels`), unos 120 intervalos de 10 s a 1 día alineados a la hora local (`tz` en minutos al este de UTC); `n` null antes de la línea más vieja guardada |
| GET `/api/logs/facets?q=&from=&to=` | `{hosts, sources, units, levels: [{value, n}], total, approx, dropped: {rate: {equipo: n}, queue}, took_ms}`: cada faceta se cuenta con todos los filtros menos el suyo; `dropped` es lo descartado desde que arrancó el server |
| topic `logs.tail.<filtro>.` | `{lines: [Line], repeats: [{id, repeat, last_ts}], skipped}` una vez por segundo con las líneas nuevas que coinciden (de la más vieja a la más nueva). `<filtro>` es la búsqueda en base64url sin relleno; el punto final evita que un topic sea prefijo de otro. Solo se arma para los filtros que alguien mira y no se repite al conectarse |

`from` y `to` en ms (por defecto, las últimas 24 h); `since:` dentro de `q` achica el rango.
Errores de sintaxis: 400 con el mensaje para mostrar. `Line`: `{id, ts, host, source, unit,
level, msg, fields?, repeat?, last_ts?}`; `id` = `ts<<10 | nivel<<7 | contador` (ordenar por
id es ordenar por hora); `repeat` y `last_ts` solo si la línea se repitió.

**Sintaxis de búsqueda** (todo se combina con Y; `-` adelante excluye):

| Escribís | Encuentra |
|---|---|
| `disco lleno` | las dos palabras, en el mensaje o la unidad (sin distinguir mayúsculas ni tildes) |
| `conex*` | palabras que empiezan así |
| `"no space left"` | la frase exacta |
| `-timeout`, `-"una frase"` | sin esa palabra o frase |
| `host:hub`, `host:hub\|server` | de esos equipos (repetir la clave también suma: `host:hub host:server`) |
| `source:docker` | fuente: `docker`, `journald`, `sentinel` |
| `unit:frigate`, `unit:cron*`, `unit:"mi unidad"` | unidad o contenedor, con comodín; `unit:ssh` también encuentra `ssh.service` |
| `level:error`, `level:>=warn` | nivel exacto o con `>=`, `>`, `<=`, `<` (debug < info < notice < warn < error < crit) |
| `since:15m`, `since:7d` | solo lo último (s, m, h, d, w) |

**Total aproximado.** Sin texto sale de los conteos por día, hora y minuto (exacto salvo los
bordes de más de 3 días atrás, que se cuentan por hora entera). Con texto, es lo que encuentra
el índice (el nivel está en el id) por la proporción de los conteos que pasa los filtros de
equipo, fuente y unidad (`approx: true`). Las facetas y el histograma con texto y esos filtros
miran las últimas 50.000 líneas que coinciden.

**Rendimiento** (`go test ./internal/logs -run '^$' -bench Queries -benchtime 10x`): 1 M de
líneas sintéticas en 7 días (4 equipos, 40 unidades), base de 330 MB. En un i7-13700H todas
las consultas tardan menos de 135 ms: búsqueda sin texto 17–36 ms, palabra común 71 ms, rara
30 ms, frase 57 ms, prefijo 102 ms, texto y filtros 90 ms, `unit:frigate* level:>=warn` 134 ms;
histograma 8–80 ms; facetas 4–110 ms. La escritura: unas 17.000 líneas/s en tandas de 5.000.
En el i5-10400 del server se espera hasta 1,5 veces eso (modernc es SQLite traducido a Go:
2–3 veces más lento que el de C; por eso las sumas se hacen en Go y no con `GROUP BY`).

### alerts (Alertas)
| Método y ruta | Qué |
|---|---|
| GET `/api/alerts/active` | `{alerts: [Alert], counts: {info, warn, crit}, total, top}`: las abiertas, de la más grave a la menos; `counts` y `top` cuentan solo las disparadas (no silenciadas ni reconocidas) |
| GET `/api/alerts/history?severity=&rule=&state=open\|resolved&q=&before=&limit=` | `{items: [Alert], next}`: de la más nueva a la más vieja; `severity` es mínima; `next` es el cursor para `before` |
| GET `/api/alerts/rules` | `{rules: [Rule + {title, meta: {kind, title, help, source, unit, threshold, min, max, exclude, hysteresis}, active}], logs_rule, temp_warn}` |
| PUT `/api/alerts/rules` | `[Rule]` (la lista entera) → lo mismo que el GET; 400 con `{error, errors: {"<id>.<campo>": msg}}` y no se guarda nada. Las integradas no se pueden borrar; las de logs nuevas van sin `id` |
| POST `/api/alerts/{id}/silence` | `{minutes}` o `{until_resolved: true}` (los dos vacíos sacan el silencio) → la alerta |
| POST `/api/alerts/{id}/ack` | `{ack: bool}` → la alerta |
| GET `/api/alerts/channels` | `{channels: [{id, label, enabled, missing?, min_severity, quiet?, quiet_crit, last: {ts, ok, error?, test?} \| null}], base_url, ha_services}` |
| POST `/api/alerts/test` | `{channel}` → manda un mensaje de prueba con lo guardado (aunque el canal esté apagado); 502 con el error si falla |
| topic `alerts.active` | lo mismo que `/api/alerts/active`, cada vez que cambia (siempre, haya o no quien mire) |

`Alert`: `{id, key, rule, rule_name, subject, severity: info\|warn\|crit, title, text, limit,
value, link, started, ended?, acked_at?, notified, silenced_until?, silenced_resolve?, state:
firing\|silenced\|acknowledged\|resolved}`. `Rule`: `{id, kind, name?, enabled, severity,
threshold, for (s), window? (s), query?, exclude: []}`.

**Qué escucha.** Solo topics baratos, que los módulos publican igual: `hosts.live.` y
`hosts.removed`, `power.live`, `apps.states`, `home.health`, `billing.subsidy`,
`security.findings` (regla "Hallazgo de seguridad crit nuevo", prendida, se puede apagar) y un
`logs.tail.<búsqueda>.` por regla de logs (el filtro se aplica en memoria a lo que entra). No
se suscribe a `hosts.detail` (haría que los agentes manden el detalle), `apps.stats`,
`home.states` ni `home.entity`. Evalúa cada `alerts.interval` y, con un segundo de espera,
cuando llega algo. Las reglas de una fuente que todavía no mandó nada no evalúan, y los primeros
5 minutos no disparan las que dependen de "ya no llega" (equipo desconectado).

**Estados.** Una regla dispara cuando la condición se cumple durante `for`; se resuelve cuando
está bien (debajo del umbral menos la histéresis de la regla) durante `alerts.resolve_after`.
Silenciar vale para la clave regla|recurso (1 h, 8 h, 24 h o hasta que se resuelva): no avisa
pero se ve. Reconocer marca que alguien la vio: no se vuelve a avisar, y sale del contador.
Al disparar y al resolverse escribe una línea en Logs (fuente `sentinel`, unidad `alerts`).

**Avisos.** Lo que dispara junto (dentro de `alerts.group_wait`) sale en un solo mensaje por
canal. Cada canal tiene severidad mínima y horario silencioso (lo que dispara en ese horario no
se manda después; las críticas pasan si `quiet_crit`). El link es `alerts.base_url` o, vacío,
`https://<nombre de Tailscale>` (`core.Hooks.TailnetHost`). Historia en `alerts_history` (borra
lo resuelto de más de `alerts.history_days` y, si falta lugar, lo más viejo resuelto).

### security (Seguridad)
Solo mira: no cambia nada en ningún equipo. Corre al arrancar (1 minuto después), cada
`security.every` (6 h) y con "Escanear ahora". Lo caro (puertos de toda la LAN, CVEs) solo a
pedido.

| Método y ruta | Qué |
|---|---|
| GET `/api/security/summary` | `Summary`: `{score, grade, how, counts: {ok, info, warn, crit}, accepted, checks, last_scan: {started, ended, trigger, took_ms} \| null, next_at?, running, every, lan_scan: {available, running, done, total, started?, ended?, error?}, cve: {tool, running, last_at?, error?}, agents_pending}` |
| GET `/api/security/findings?severity=&category=&host=&state=open\|accepted\|resolved\|all` | `[Finding]`: `severity` es mínima; sin `state`, todos |
| GET `/api/security/checks` | `[Check]`: todo lo que se mira, también lo que está bien |
| POST `/api/security/scan` | sin cuerpo: escaneo normal; `{lan_ports: true}`: puertos de toda la LAN; `{cves: true}`: CVEs de las imágenes. 202 con el resumen; 503 si falta nmap o trivy/grype |
| POST `/api/security/findings/{id}/accept` | `{reason}` (obligatorio, hasta 300 caracteres) → el hallazgo; 400 sin motivo, 404 si no existe |
| POST `/api/security/findings/{id}/unaccept` | → el hallazgo |
| topic `security.summary` | el resumen, cuando cambia (escaneo, accept, progreso de la LAN) |
| topic `security.findings` | `{scan_at, open: [{id, check, category, host, severity, title, link}]}`: lo escucha Alertas |

`Finding`: `{id, check, category: server\|docker\|net\|tailscale\|home\|sentinel\|agents, host,
resource, severity: info\|warn\|crit, title, detail, fix, command?, link?, first_seen,
last_seen, state: open\|accepted\|resolved, resolved_at?, accepted_at?, accepted_reason?}`. El
id es estable (hash de check, host y recurso): si algo se arregla queda resolved y, si vuelve,
se reabre con la primera vez de antes (y sigue accepted si lo estaba). `Check`: `{id, title,
source, category, host, result: ok\|info\|warn\|crit\|skip\|error, note, ran_at, open}`. Un
chequeo que no se pudo hacer (skip o error) no toca los hallazgos que había.

**Score**: `100 − 25·crit − min(5·warn, 35) − min(info, 5)` contando los open (los accepted no
cuentan); A desde 90, B desde 75, C desde 60, D desde 40, F debajo. Con los topes, sin crit la
nota más baja es C: muchos warn o info no pesan como un crit.

**Un arreglo, un hallazgo.** Lo que se arregla con el mismo comando o en el mismo lugar va en
un solo hallazgo con la lista en el detalle: los `.env` (un `chmod` con todas las rutas),
"Falta reiniciar" (actualizaciones que lo piden y un kernel más nuevo), SSH con contraseña
(`PasswordAuthentication` y `KbdInteractiveAuthentication`), los paquetes pendientes (warn si
alguno es de seguridad), los perfiles del firewall de Windows, los puertos sensibles de cada
container, los containers con red host, las imágenes `:latest` viejas, los devices nuevos,
desconocidos o con panel web sin TLS, los nodos compartidos, los updates de Home Assistant,
los nombres permitidos raros y "Sentinel no tiene login y se ve desde la red" (que incluye
dónde escucha). La migración 2 borra los hallazgos con la forma de antes (no se arreglaron:
se juntaron).

**Tablas**: `security_findings` (borra los resueltos de más de `security.history_days` y, si
falta lugar, los resueltos más viejos), `security_checks`, `security_facts` (el último informe
de cada agente) y `security_kv`. Settings: `security.every`, `security.image_max_age_days`
(90), `security.new_device_days` (7), `security.key_expiry_days` (14), `security.history_days`
(90).

**De dónde sale cada cosa.** El server corre como root con `ProtectSystem=strict`, así que lee
lo mismo que un admin pero no escribe. Los agentes juntan lo mismo (`internal/secfacts`) y lo
mandan en el push; el agente de Linux corre con `DynamicUser`, así que lo que necesita root
(`/etc/shadow`, `nft`, `iptables`) queda en skip y se dice por qué.

| Check | Categoría | Qué marca | Fuente |
|---|---|---|---|
| `listen` | Server/Agentes | puertos en todas las interfaces o en la LAN: crit telnet y la API de Docker sin TLS, warn FTP/VNC/RDP/SMB y bases de datos, info MQTT y UPnP; el resto junto como info. Localhost, Tailscale y docker0 no cuentan | `ss -Htulpn` (sin ss, `/proc/net/tcp*`); Windows: `Get-NetTCPConnection` |
| `ssh` | Server/Agentes | `PasswordAuthentication yes` o `KbdInteractive` (un warn), `PermitRootLogin yes` (warn; crit si además acepta contraseñas), `PermitEmptyPasswords` (crit) | `sshd -T` o `sshd_config` + `sshd_config.d` (Include, gana el primero) |
| `firewall` | Server/Agentes | sin firewall o con entrada abierta (warn; en Windows, uno para todos los perfiles) | `ufw.conf`, `nft list ruleset`, `iptables -S INPUT`; Windows: `Get-NetFirewallProfile` |
| `intrusion` | Server | SSH expuesto sin fail2ban ni CrowdSec (info) | `/proc/*/comm`, socket de fail2ban |
| `updates` | Server/Agentes | paquetes pendientes (info; warn si alguno es de seguridad), sin unattended-upgrades (info), "Falta reiniciar" (warn) con los motivos: actualizaciones que lo piden y un kernel más nuevo | `apt list --upgradable` (sin `apt update`), update-notifier, `apt.conf.d`, `/var/run/reboot-required`; Windows: claves RebootRequired |
| `kernel` | Server/Agentes | hay un kernel más nuevo instalado que el que corre: va como motivo de "Falta reiniciar" (solo si no hay chequeo de updates, como hallazgo propio) | `/proc/sys/kernel/osrelease` y `/boot/vmlinuz-*` |
| `users` | Server/Agentes | otro usuario con UID 0 (crit), usuario con shell y contraseña vacía (crit). Nunca se lee ni se guarda un hash: solo si el campo está vacío | `/etc/passwd`, `/etc/shadow` |
| `files` | Server/Agentes | `secrets.json` de Sentinel legible por el grupo u otros, los `.env` de los proyectos de compose legibles por otros (un warn con todas las rutas). Solo permisos y ruta, nunca el contenido | `stat` |
| `disk` | Server/Agentes | disco raíz ≥ 90 % (warn) o ≥ 97 % (crit) | `hosts.live` |
| `time` | Server/Agentes | hora sin sincronizar (warn) | timesyncd, `timedatectl`, `chronyc` |
| `defender` | Agentes (Windows) | Defender apagado, sin tiempo real o firmas de más de 7 días | `Get-MpComputerStatus` |
| `docker_privileged` | Docker | `privileged` (warn) | API de Docker (solo GET, por el socket) |
| `docker_sock` | Docker | docker.sock montado sin socket-proxy (warn; `:ro` no alcanza) | Mounts |
| `docker_net` | Docker | containers con `network_mode: host` (un info), `cap_add` peligrosas (warn) | HostConfig |
| `docker_root` | Docker | containers que corren como root (info, uno solo para todos) | Config.User |
| `docker_images` | Docker | `:latest` de más de `security.image_max_age_days` (un info con la lista; warn si alguna pasa el cuádruple) | `/images/json` |
| `docker_health` | Docker | unhealthy (warn), sin restart policy (info) | State.Health, RestartPolicy |
| `docker_ports` | Docker | bases de datos y paneles de admin publicados en 0.0.0.0 (un warn por container) | puertos publicados |
| `docker_cves` / `cve_tool` | Docker | CVEs críticas (crit) o altas (warn) por imagen, a pedido; sin trivy ni grype, un info con cómo instalarlo (Sentinel no lo instala) | `trivy image` o `grype` |
| `net_ports` | Red | puertos riesgosos del último escaneo de cada equipo: la misma tabla que `listen` (SMB en una PC o un NAS, info), HTTP sin TLS (un info con todos los devices; el router aparte) | topic `net.devices` |
| `net_new` / `net_unknown` | Red | devices vistos por primera vez en `security.new_device_days` y devices sin nombre ni fabricante ni tipo (un info cada uno, con la lista; uno nuevo no se repite como desconocido) | `net.devices` |
| `net_scan` | Red | cuántos devices tienen port scan; "Port scan de la LAN" corre `nmap -F` de a un device, con 2 s entre equipos (`core.Hooks.NetScanPorts`) | `net.devices`, Red |
| `net_router` | Red | siempre skip: desde adentro de la LAN no se puede saber si la admin del router se ve desde internet | — |
| `ts_keys` | Tailscale | llaves vencidas o que vencen en `security.key_expiry_days` (warn; la del server en menos de 3 días, crit) | `tailscale status --json` |
| `ts_shared` | Tailscale | nodos compartidos desde otro tailnet (un info con la lista) | `ShareeNode` |
| `ts_funnel` / `ts_serve` | Tailscale | Funnel prendido (crit); lo que publica serve (nota) | `tailscale serve status --json` |
| `ha_version` / `ha_updates` | Home Assistant | un hallazgo con todos los updates: warn si está Core, el sistema o el Supervisor; si son de HACS o integraciones, info | módulo Hogar (`core.Hooks.HomeSecurity`) |
| `ha_integrations` | Home Assistant | integraciones con error (info) | config entries |
| `ha_users` | Home Assistant | el token de Sentinel es de un admin (warn) | `auth/current_user` |
| `sentinel_listen` / `sentinel_login` | Sentinel | si escucha fuera de localhost, docker0 y Tailscale, un warn (no tiene login); dónde escucha va en la nota | `--listen` (`core.Hooks.Listen`) |
| `sentinel_hosts` | Sentinel | `*` o IPs públicas en `core.allowed_hosts` (un warn con la lista) | setting |
| `sentinel_agents` | Sentinel | agentes con versión vieja (info; otra major o minor, warn) | `hosts.live` |
| `agent_report` | Agentes | el agente no manda el informe de seguridad: "actualizalo" (info) | push del agente |

### compat
`GET /api/live` con el formato de consumo-pc (lo leen sensores REST de Home Assistant). Para
equipos nuevos, mejor `/api/hosts/{id}/ha` y su package.

## Protocolo de las placas

Una placa ESP32 no puede entrar a Tailscale, así que `hosts.device_listen` abre un puerto aparte
en la LAN con solo dos rutas, las dos con `Authorization: Bearer <token de la placa>`. El tipo es
`core.DevicePush` (`internal/core/deviceproto.go`); la otra punta es sentinel-esp.

- `POST /device/push`: estado y logs cada `hosts.device_interval`. La respuesta trae `interval` y,
  si hay un firmware para instalar, `update: {id, md5, size}`. Con alguien mirando el detalle o un
  firmware pendiente, el intervalo baja a 5 s.
- `GET /device/firmware/{id}`: el `.bin` pedido.

El id de un firmware son los primeros 8 bytes del SHA-256 del `.elf`, que viene dentro del `.bin` y
la placa informa en cada push: así se sabe qué corre de verdad. El firmware nuevo queda a prueba
hasta que un push llega bien; si no lo logra en 5 minutos (o se cuelga antes), el bootloader vuelve
al anterior y el pedido termina en `failed`.

La red, la dirección y el token quedan en la NVS de la placa después del primer push. Por eso un
firmware compilado por el server, que no los trae, sigue conectando.

## Protocolo del agente

`POST /api/hosts/push`, `Authorization: Bearer <token del agente>` (se genera al dar de alta
el equipo en Settings → Hosts), cuerpo JSON (gzip si `Content-Encoding: gzip`):

```json
{ "id": "hub", "hostname": "...", "os": "linux", "arch": "arm64", "version": "0.2.0",
  "ts": 1765000000, "metrics": { ...resumen: cpu, ram, temp, red, disco, carga... },
  "detail": { ...solo si el server lo pidió: núcleos, procesos, discos, sensores... },
  "logs": [ core.LogLine ... ],
  "security": { ...solo si el server lo pidió: core.SecurityFacts... } }
```

Desde la versión con auto-update el cuerpo suma `"self_update": true|false` (siempre) y
`"update_error": "..."` (solo si falló un pedido de actualización).

Respuesta: `{ "interval": 10, "detail": false, "logs": true, "security": false, "update": "1.3.0" }`
(`update` solo mientras hay un pedido). El server le dice al agente
cada cuánto mandar y si hace falta el detalle (solo cuando alguien mira ese equipo en la UI):
así el agente casi no hace nada la mayor parte del tiempo.

`security` (opcional, desde v1.2) pide el informe de seguridad (`core.SecurityFacts`: puertos,
sshd, firewall, updates, usuarios sin hashes, permisos de archivos, Defender en Windows). El
server lo pide cuando no tiene uno de menos de `security.every` o hubo un "Escanear ahora"; el
agente lo junta en segundo plano (en Windows tarda unos 20 s) y lo manda en el push siguiente.
Un agente viejo ignora el campo y no manda nada: después de 3 pedidos y 5 minutos aparece el
hallazgo "el agente no informa seguridad, actualizalo".

`logs` sigue al setting `hosts.logs` (prendido por defecto). Con logs, el agente lee
`journalctl -f -o json` (sigue desde el último cursor aceptado) y, cada 5 s como mucho, los
contenedores de Docker con el driver `json-file` o `local` por el socket
(`/containers/{id}/logs?since=`); los que usan el driver `journald` ya vienen por journalctl
con fuente `docker`. Hasta 256 líneas de journald y 256 de Docker por push. El server mismo
corre el mismo loop en proceso, así que sus logs entran igual.

El id del equipo es el del token (el que se le dio al darlo de alta en Settings → Hosts);
`--id` del agente tiene que coincidir, porque es el `host` de sus líneas de log. Un enchufe
se asocia a un equipo con su `host_id` (Settings → Energía): puede ser un id que todavía no
mandó datos (por ejemplo `pc_main` para el enchufe "PC main"), y la potencia aparece en el
equipo apenas empieza.

### Por sistema

| | Linux (hub, otros) | Windows (PC main) |
|---|---|---|
| Servicio | systemd `sentinel-agent` (`deploy/sentinel-agent.service`, DynamicUser) | servicio nativo `SentinelAgent` (`golang.org/x/sys/windows/svc`), LocalSystem |
| Instalar | `deploy/install-agent.sh` | `deploy/install-agent.ps1` |
| Token | `/etc/sentinel/agent.token` (credencial de systemd) | `%ProgramData%\Sentinel\agent.token`, solo SYSTEM y Administradores |
| Resumen | `/proc`, `/sys` con pread | GetSystemTimes, GlobalMemoryStatusEx, GetIfTable2 |
| RAM del detalle | por cgroup (contenedores, docker, servicios, sesiones, kernel, caché, `unit:*`) | procesos, kernel, modificada, caché (en espera), `proc:*`, `commit`/`commit_limit` |
| Temperatura y potencia de CPU | hwmon, RAPL de `/sys` | zonas térmicas de ACPI y RAPL (contadores del kernel, sin drivers) o PawnIO si está |
| GPU | NVML (amd64) | NVML (`nvml.dll`) |
| Logs (`source`) | journald (`journald`, unit = unidad o contenedor), cursor en `StateDirectory` | Event Log System y Application, advertencia o más (`eventlog`, unit = proveedor), marcador por canal en `%ProgramData%\Sentinel` |
| Actualizar | botón Update de la UI (`sentinel-agent-update.path`/`.service`), `sentinel agent update` o `install-agent.sh --update` | botón Update de la UI (el servicio se actualiza solo), `sentinel agent update` o `install-agent.ps1 -Update` |

`sentinel agent update` baja de la última release de GitHub el asset
`sentinel-<os>-<arch>[.exe]`, lo verifica contra `SHA256SUMS` y corriéndolo (`version`), lo
reemplaza y reinicia el servicio. Los assets los deja `deploy/Dockerfile`. `--version X.Y.Z`
pide una release puntual; nunca baja de versión salvo con `--allow-downgrade` (la UI no lo
usa). En Linux, como root, además instala o pone al día las units del auto-update (abajo),
aunque ya esté en la última.

### Auto-update del agente

El botón Update (detalle del host, Settings → Hosts, "Update all" en Hosts) hace
`POST /api/hosts/{id}/agent-update`. El server guarda el pedido (`hosts_updates`, uno por
agente) y en la respuesta de cada push de ese agente manda `update: "X.Y.Z"` hasta que:

- el agente vuelve con `version` ≥ X.Y.Z → `done`;
- el agente manda `update_error` → `failed` con ese motivo;
- pasan 10 minutos desde el pedido (con o sin pushes) → `failed` ("el agente no volvió con la
  versión X en 10 minutos").

**Versión del agente.** El agente y el server salen del mismo binario y del mismo tag, pero un
agente no tiene que seguir cada versión: `core.AgentVersion` es la última versión que cambió
algo del agente (`internal/agent`, `internal/sysinfo`, `internal/secfacts`, el protocolo en
`core/agentproto.go`). Va en cada agente como `required`; con esa versión o una más nueva el
agente está al día (UI y el hallazgo "Agente desactualizado" de Seguridad), aunque el server
sea más nuevo. Se sube a la versión nueva en el commit que toca algo de eso.

Lo que instala el Update (`latest`) es la versión del server, que trae un agente igual o más
nuevo que `required`. Con el setting `hosts.agent_latest_github` se consulta también
`releases/latest` de GitHub, como mucho cada 6 h, y vale la más nueva de las dos; sin red
queda la del server.

El agente solo acepta una versión `X.Y.Z` (nada de sufijos, rutas ni flags), más nueva que la
suya; nunca ejecuta otra cosa de la respuesta. Baja `sentinel-<os>-<arch>` de la release de
**esa** versión y lo verifica contra el `SHA256SUMS` de la misma release. Un agente viejo
ignora `update` y no manda `self_update`: la UI muestra "Update manual" con el comando.

| | Linux | Windows |
|---|---|---|
| `self_update` | corre con `STATE_DIRECTORY` y `sentinel-agent-update.path` está habilitada (`paths.target.wants`) | corre como servicio con token elevado (LocalSystem) y puede escribir la carpeta del `.exe` |
| Qué hace el agente | escribe `update-request` (solo `X.Y.Z\n`, con un rename) en su StateDirectory y borra el `update-result` anterior | `doUpdate` en otra goroutine: baja, verifica, renombra el `.exe` en uso a `.old`, pone el nuevo y lanza `sentinel agent restart` (proceso aparte) que reinicia `SentinelAgent` |
| Quién reemplaza el binario | `sentinel-agent-update.service` (oneshot, root) | el agente (LocalSystem) |
| Error | el updater deja `update-result` (`{version, ok, error, ts}`) y el agente lo manda en `update_error` | el de `doUpdate` o el de lanzar el reinicio, en `update_error` |

Units de Linux (`deploy/`, copiadas en `internal/agent/units.go`; un test comprueba que sean
iguales):

- `sentinel-agent-update.path`: `PathExists=/var/lib/private/sentinel-agent/update-request`
  (con `DynamicUser` el StateDirectory real está en `/var/lib/private`).
- `sentinel-agent-update.service`: `Type=oneshot`, corre
  `sentinel agent update --request /var/lib/private/sentinel-agent/update-request`. Lee el
  archivo sin seguir links (`O_NOFOLLOW`, archivo común, 64 bytes como mucho) y lo borra antes
  de hacer nada; si no es una versión `X.Y.Z` lo descarta sin repetir el contenido. Escribe
  `update-result` con un temporal nuevo y un rename (no sigue un link que haya dejado el
  agente). `ProtectSystem=strict` con escritura solo en `/usr/local/bin`,
  `/etc/systemd/system` y el StateDirectory del agente.

Las instalan `install-agent.sh` (instalación y `--update`) y `sentinel agent update` como root
si faltan o cambiaron (`systemctl enable --now sentinel-agent-update.path`).

**Primera vez** (agentes instalados antes del auto-update): un update manual.

- Linux: `sudo sentinel agent update && sudo sentinel agent update`. La primera pasada (el
  binario viejo) baja la versión nueva; la segunda, ya con el binario nuevo, instala las units
  y reinicia el agente, que desde ahí informa `self_update: true`. Con `install-agent.sh
  --update` desde una copia nueva de `deploy/` alcanza con una.
- Windows: `& "$env:ProgramFiles\Sentinel\sentinel.exe" agent update` (o
  `install-agent.ps1 -Update`) en PowerShell como administrador, una vez.

## Versiones

| Versión | Contenido |
|---|---|
| v0.1.x | Base, UI (estructura, tema, logo), Energía + Facturas, Apps, Equipos (server y agentes Linux), Settings |
| v0.2.0 | Logs |
| v0.3.0 | Hogar (Home Assistant) |
| v0.4.0 | Agentes completos (Windows, actualización, enchufe ↔ equipo) |
| v0.5.0 | Look estilo Neovim/Ethereon, acento a elección |
| v0.6.0 | Red |
| v0.7.0 | Datos de los equipos y la tarifa para Home Assistant (reemplazo de la integración Glances) |
| v0.8.0 | Alertas |
| v1.0.0 | Reemplaza Beszel, Dozzle, Glances y Dashy |

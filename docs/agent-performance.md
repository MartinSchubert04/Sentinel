# Consumo del agente

Presupuesto del agente en el hub (Raspberry Pi 5 de 4 GB, Debian 13 arm64, kernel con páginas
de 16 KB, que además es el kiosco táctil), con intervalo de 10 s:

| | RSS | CPU (promedio, % de un núcleo) |
|---|---|---|
| Sin nadie mirando (solo resumen) | < 10 MB | < 0,2 % |
| Con el detalle pedido cada 10 s | razonable | < 2 % |

## Cómo se midió

- Binarios `linux/arm64` compilados con `CGO_ENABLED=0 -trimpath -ldflags '-s -w'` (Go 1.27).
- Un receptor de prueba en el mismo hub (`cmd/agent-testrecv`, `POST /api/hosts/push` con
  respuesta fija: intervalo 10 s, con o sin detalle y logs). Cada variante del agente corre
  como un proceso aparte contra ese receptor, todas a la vez, con el hub en su uso normal
  (kiosco encendido).
- `cmd/agent-testrecv/measure.sh` sobre los procesos corriendo, sin tocarlos:
  - CPU: tiempo en CPU de todos los hilos (`/proc/<pid>/task/*/schedstat`, en ns) entre el
    principio y el final de la ventana. `utime+stime` de `/proc/<pid>/stat` se cuenta en ticks
    de 10 ms y no alcanza: el agente usa 1 o 2 ticks en 5 minutos.
  - RSS: `VmRSS` cada 10 s (promedio y máximo) y, al final, `RssAnon` (lo propio: heap, pilas)
    y `Pss` de `smaps_rollup`.
  - Ojo con Pss: varias copias del mismo binario se reparten sus páginas, así que Pss sale
    más bajo que en producción (una sola copia). Para comparar vale RSS.
- El consumo-pc viejo, que ya corría en el hub como servicio de usuario, se midió igual sin
  pararlo.
- Benchmarks de Go sobre el `/proc` real (test binario compilado para arm64 y corrido en el
  hub; y para amd64 en el server).

Reproducir (en el hub, con los binarios en una carpeta temporal):

```sh
./agent-testrecv -listen 127.0.0.1:8801 &                 # resumen solo
./agent-testrecv -listen 127.0.0.1:8803 -detail &         # pide el detalle
SENTINEL_TOKEN=prueba ./sentinel agent --server http://127.0.0.1:8801 --id a & echo "a=$!" >> pids
sh measure.sh 600 $(cat pids)
```

## Resultado final (hub, 10 minutos, binario de esta rama)

Ventana de 10 minutos, todos a la vez, con el kiosco andando. Configuración final:
cliente mínimo, GOMAXPROCS=1, `FreeOSMemory` después de cada detalle, tope de memoria de 16 MB.

| Proceso | CPU % de un núcleo | RSS prom. | RSS máx. | Anon (propio) | ¿Presupuesto? |
|---|---|---|---|---|---|
| Agente, resumen, **https** (el caso real: `tailscale serve`) | 0,0033 | 7,3 MB | 7,3 MB | 2,3 MB | sí (< 10 MB, < 0,2 %) |
| Agente, resumen, http | 0,0027 | 6,6 MB | 6,6 MB | 1,9 MB | sí |
| Agente, detalle cada 10 s, http | 0,0697 | 7,8 MB | 7,8 MB | 2,9 MB | sí (< 2 %) |
| Agente, detalle cada 10 s, **https** | 0,0763 | 8,7 MB | 8,8 MB | 3,6 MB | sí |
| Agente, con logs, http | 0,0050 | 7,7 MB | 7,9 MB | 3,1 MB | sí |
| `journalctl -f` que lanza el agente con logs | 0,0018 | 11,0 MB | 11,1 MB | 1,6 MB | aparte (ver abajo) |
| **consumo-pc viejo** (mismo hub, misma ventana) | 0,0749 | 13,8 MB | 14,1 MB | 5,7 MB | — |

Contra consumo-pc (que además servía su web y escribía SQLite): ~45 % menos de RSS y ~20
veces menos CPU sin nadie mirando; con el detalle pedido todo el tiempo, igual de CPU que
consumo-pc en reposo y ~40 % menos de memoria.

El payload pesa ~360 B (resumen) y ~2,6 KB con detalle en el hub.

Los logs: `journalctl` tiene 11 MB de RSS, pero lo propio son 1,6 MB; el resto son los
archivos del journal mapeados (páginas de la caché de disco, compartidas y que el kernel
puede soltar). Solo corre mientras el server pide logs. Leer el journal sin journalctl
(parsear los archivos `.journal` en Go, sin cgo) ahorraría ese proceso; queda pendiente si
los logs del hub terminan pedidos todo el tiempo.

### Instalado como servicio endurecido

Se probó en el hub el agente como unidad transitoria (`systemd-run`) con las mismas
propiedades que `deploy/sentinel-agent.service` (DynamicUser, systemd-journal,
ProtectSystem=strict, ProtectHome, PrivateDevices, etc.) y se borró al terminar: ve todos
los procesos, los sensores (cpu_thermal, rp1_adc, pwmfan), el desglose de RAM por proceso y
el journal del sistema completo.

En todos los casos el agente queda adentro del presupuesto con mucho margen de CPU: el
resumen cuesta del orden de 0,003 % de un núcleo (unos 0,3 ms cada 10 s) y el detalle
completo ~0,07 % (unos 7 ms cada 10 s, la mayor parte en el kernel generando
`/proc/<pid>/stat` de ~360 procesos). La memoria es lo que hay que cuidar: el RSS está
dominado por las páginas del propio binario (`RssFile`, ~4,5–5 MB: en este kernel las
páginas son de 16 KB y el fault-around trae vecinas) y lo propio (`RssAnon`) es 1,5–4 MB.

## Qué se probó y qué quedó

Mediciones en el hub, intervalo 10 s, cada fila un proceso distinto corriendo a la vez.

### Ronda 1 (6 minutos; CPU por `utime+stime`, resolución de 0,003 %)

| Variante | CPU % | RSS prom. | RSS máx. | Anon | Hilos |
|---|---|---|---|---|---|
| Cliente mínimo, http, GOGC=25 | 0,006 | 7,6 MB | 7,8 MB | 2,9 MB | 9 |
| Cliente con `net/http`, http | 0,006 | 8,6 MB | 8,8 MB | 3,2 MB | 9 |
| Cliente mínimo, GOGC=100 sin tope | 0,003 | 6,5 MB | 6,5 MB | 1,9 MB | 7 |
| Cliente mínimo, https | 0,003 | 8,2 MB | 8,5 MB | 3,4 MB | 9 |
| Cliente mínimo + `net/http` y `modernc.org/sqlite` importados (el binario con el server) | 0,003 | 7,0 MB | 7,0 MB | 2,2 MB | 7 |
| Con detalle cada 10 s | 0,069 | 8,8 MB | 9,1 MB | 4,2 MB | 10 |
| Con logs (el agente) | 0,003 | 8,3 MB | 8,5 MB | 3,8 MB | 9 |
| Con logs: `journalctl -f` (proceso aparte) | 0,000 | 10,2 MB | 10,2 MB | 1,6 MB | 1 |
| `net/http` + https | 0,006 | 9,3 MB | 9,7 MB | 3,9 MB | 9 |
| consumo-pc viejo (servicio de usuario) | 0,072 | 13,8 MB | 14,3 MB | 5,6 MB | 9 |

### Ronda 2 (10 minutos; CPU por `schedstat`, en ns)

| Variante | CPU % | RSS prom. | RSS máx. | Anon |
|---|---|---|---|---|
| Resumen, GOGC=25 + tope 16 MB, GOMAXPROCS=4 | 0,0033 | 6,3 MB | 6,3 MB | 1,9 MB |
| Resumen, GOGC=100 sin tope | 0,0033 | 6,5 MB | 6,5 MB | 1,9 MB |
| Resumen, GOMAXPROCS=1 | 0,0028 | 6,0 MB | 6,1 MB | 1,5 MB |
| Resumen, GOMAXPROCS=1, GOGC=100 sin tope | 0,0027 | 6,1 MB | 6,1 MB | 1,4 MB |
| Resumen, GOMAXPROCS=2 | 0,0032 | 6,3 MB | 6,3 MB | 1,6 MB |
| Detalle, GOMAXPROCS=4 | 0,0668 | 9,2 MB | 9,6 MB | 4,7 MB |
| Detalle, GOMAXPROCS=1 | 0,0658 | 8,4 MB | 8,8 MB | 3,8 MB |
| Detalle, GOMAXPROCS=1 + `FreeOSMemory` después de cada detalle | 0,0739 | 7,7 MB | 7,7 MB | 2,8 MB |
| Detalle, GOMAXPROCS=4 + `FreeOSMemory` | 0,0768 | 8,1 MB | 8,2 MB | 3,4 MB |
| Resumen, https, GOMAXPROCS=1 | 0,0041 | 7,7 MB | 7,9 MB | 2,8 MB |
| consumo-pc viejo | 0,0747 | 13,7 MB | 14,1 MB | 5,6 MB |

Entre una corrida y otra del mismo binario el RSS varía hasta ~1 MB (cuántos hilos llegó a
crear el runtime, qué páginas del binario tocó): las diferencias menores a eso no se toman
como resultado.

### Técnicas

| Técnica | Resultado | Quedó |
|---|---|---|
| Leer el resumen de `/proc` con archivos abiertos y `pread` en un buffer fijo, parsers sobre `[]byte` | `Metrics` 84 µs y **0 asignaciones** por tick en el hub (benchmark) | sí |
| `fstatfs` sobre un fd de `/` en vez de `syscall.Statfs("/")` | `Statfs` asignaba el camino en cada tick: de 1 a 0 asignaciones | sí |
| JSON del resumen escrito a mano | 1,5 µs y 0 asignaciones contra 4,6 µs y 512 B con `encoding/json` (benchmark en el hub). Invisible en CPU a 10 s; se queda porque no genera basura y un test lo compara con `encoding/json` campo por campo | sí |
| Cliente HTTP/1.1 mínimo sobre `net` (keep-alive) en vez de `net/http` | ~1 MB menos de RSS (http y https), misma CPU | sí |
| No importar `net/http` en el binario | Importarlo sin usarlo (como pasa al compartir binario con el server, junto con SQLite) no cambió el RSS de forma medible: lo que pesa es el código que se ejecuta. **No hace falta un binario aparte para el agente** | — |
| `GOMAXPROCS=1` | −0,3 MB sin detalle, −0,8 MB con detalle; CPU igual | sí |
| `debug.FreeOSMemory()` después de cada push con detalle | −0,7 a −1,1 MB con detalle, +0,008 % de CPU (~0,8 ms cada 10 s) | sí (solo modo agente) |
| `GOGC=25` / `GOMEMLIMIT` | Sin diferencia medible: el heap vivo es de unos cientos de KB y el GC casi no corre. Queda un tope de 16 MB como red de seguridad | tope sí, GOGC no |
| gzip del cuerpo | El resumen pesa ~360 B y el detalle ~2,6 KB en el hub (~11 KB en el server). Un `gzip.Writer` asigna ~800 KB (BestSpeed) o ~1 MB: más que todo el heap del agente para ahorrar unos KB cada 10 s | no |
| Contenedores por cgroups v2 en vez de `GET /containers/{id}/stats` | Docker tarda ~1 s por contenedor (espera dos muestras); `cpu.stat`, `memory.current` y `/proc/<pid>/net/dev` del cgroup son microsegundos. El conteo del resumen sale de contar los cgroups (cada 30 s), sin hablar con Docker | sí |
| Desglose de RAM por `memory.stat` de cada servicio | En la Pi no existe: el kernel arranca con `cgroup_disable=memory`. Ahí se suma la memoria propia (`statm`: residente − compartida) de cada proceso según su cgroup, leído una sola vez por proceso | sí, con las dos fuentes |
| Logs con `journalctl -f -o json --output-fields=...` solo mientras el server los pide | El agente casi no cambia (+0,5 MB por el buffer de lectura); `journalctl` es otro proceso de ~10 MB de RSS, pero solo 1,6 MB propios (el resto son los archivos del journal mapeados, compartidos con la caché) | sí |

## Windows (PC main)

Medido en una notebook con Windows 11 (i7-13700H, 20 hilos, sin GPU NVIDIA, sin PawnIO, sin
ser administrador): el binario de release (`CGO_ENABLED=0 -trimpath -ldflags '-s -w'`) corrido
como proceso normal contra `cmd/agent-testrecv`, intervalo de 10 s, 5 minutos, tres agentes a
la vez. `cmd/agent-testrecv/measure.ps1` mide la CPU por `QueryProcessCycleTime` (ciclos / MHz
nominal; cruza con `TotalProcessorTime`), el working set cada 10 s, el WS privado (contador
"Proceso") y el commit.

| Modo | CPU % de un núcleo | WS prom. / máx. | WS privado | Commit | Payload |
|---|---|---|---|---|---|
| Resumen | 0,02 % | 14,3 / 16,6 MB | 3,5 MB | 48 MB | ~385 B |
| Resumen + logs (Event Log) | 0,02–0,04 % | 12,2 / 14,1 MB | 1,1 MB | 49 MB | ~480 B (13 líneas en la primera hora) |
| Con detalle | 0,24 % | 15,2 / 15,5 MB | 4,8 MB | 49 MB | ~2,8 KB |

Dentro del presupuesto (< 0,1 % de un núcleo con el resumen, < 20 MB). El working set incluye
las DLL del sistema que carga cualquier proceso (compartidas): lo propio del agente es el WS
privado. El commit es casi todo reserva del runtime de Go, no memoria usada.

Benchmarks (`go test -bench Windows ./internal/sysinfo`): `Metrics` 0,9 ms y 29 asignaciones
por tick. Lo que más tarda son los contadores de temperatura y potencia (0,4–0,7 ms) y
`GetSystemTimes`/`GetSystemInfo`.

| Probado | Resultado | Quedó |
|---|---|---|
| `GetIfTable2` en cada tick | ~3 ms: arma todas las interfaces, también las virtuales. Ahora la tabla se lee una vez por minuto para saber cuáles son físicas y entre medio `GetIfEntry2` de cada una: el resumen pasó de 4,2 ms a 0,9 ms y de 0,06 % a 0,02 % de CPU | sí |
| Temperatura y RAPL por PDH (`pdh.dll`) | +7,6 MB de working set (carga el catálogo de contadores) y nombres traducidos al idioma del sistema | no |
| Los mismos contadores por la API de PerfLib V2 (`PerfOpenQueryHandle`, `PerfQueryCounterData`) con los GUID de "Thermal Zone Information" y "Energy Meter" | +1 a 3 MB, sin nombres traducidos, sin drivers ni administrador | sí |
| Listas de memoria (en espera, modificada, libre) por `NtQuerySystemInformation` clase 80 | Funciona sin administrador; microsegundos | sí |
| IO por disco con `IOCTL_DISK_PERFORMANCE` sobre `\\.\C:` abierto sin permisos de lectura | Sin administrador; el handle queda abierto | sí |
| Event Log con `EvtSubscribe` (pull, un evento por canal) solo mientras el server pide logs | El agente espera en `WaitForMultipleObjects`: sin eventos no gasta nada. El texto sale de `EvtFormatMessage` con los metadatos del proveedor en caché | sí |

No se pudo medir: NVML (no hay GPU NVIDIA en esta máquina; `nvml_windows.go` carga
`nvml.dll` de System32 sin lanzar procesos) y el servicio instalado (hace falta administrador).

## El server midiéndose a sí mismo (RunLocal)

En el server (i5-10400F, 12 hilos, 26 contenedores, GPU NVIDIA) el mismo código corre dentro
del proceso del server. Benchmark del tick (`BenchmarkTick`, armar el payload) y el agente
corrido 5 minutos contra el receptor de prueba:

| | Tick (benchmark) | CPU % a 10 s | Payload |
|---|---|---|---|
| Resumen | 1,8 ms, 7 asignaciones (casi todo NVML) | 0,033 % | ~510 B |
| Con detalle | 34 ms de pared, ~18 ms de CPU | 0,198 % | ~10,7 KB |

El detalle en el server se reparte así (perfil de CPU): procesos 52 %, contenedores 24 %,
desglose de RAM por cgroups 18 %; casi todo es el kernel generando los archivos de `/proc` y
`/sys`. Cargar NVML (libnvidia-ml y libc por purego) suma ~20 MB de RSS al proceso que lo
use: en el server eso ya lo pagaba consumo-pc; en el hub (arm64) NVML ni se compila.


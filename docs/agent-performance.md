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

PLACEHOLDER_RESULTADOS

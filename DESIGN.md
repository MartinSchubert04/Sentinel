# DESIGN.md

El sistema de diseño de la interfaz de Sentinel. Formato:
[awesome-design-md](https://github.com/VoltAgent/awesome-design-md) (nueve secciones), como el
de Ethereon. Leelo antes de tocar la UI (`web/`).

## 1. Tema visual y atmósfera

Un monitor de la casa con pinta de editor de código: sobrio, oscuro, denso sin apretar,
"tipo Neovim". Es de la misma familia que Ethereon: el mismo tema default (grises fríos casi
neutros, un solo acento menta), los mismos controles, los mismos hovers. La base son los
grises; el color se usa con intención (acento, estados, series de los gráficos, logos de las
apps), no de adorno. Lo que importa son los números y los estados. Referencias: Ethereon,
Grafana, Better Stack, Vercel Observability, Linear.

- **Densidad:** media. Paneles con borde de 1 px, tablas para listas largas.
- **Voz:** castellano rioplatense, literal, sin metáforas. "Guardar", "Sin respuesta",
  "Apagado", "Reintentar", "Faltan 42 kWh para pasar el tope del subsidio".
- **Sin atajos estilo vim.** El único atajo es Ctrl+K (buscar y saltar a secciones, equipos,
  apps y pestañas de Settings).
- **Temas:** el default es "Ethereon" (el tema default de Ethereon). Opcionales: Neovim
  (grises neutros), Tokyo Night (el de las primeras versiones), Nord y Catppuccin (paletas de
  Ethereon). Se eligen en Settings → Apariencia o con Ctrl+K ("Tema: …") y se guardan en
  `localStorage` (`sentinel.theme`): es una preferencia del navegador, no del server. Un tema
  es solo un bloque de variables en `web/src/styles/themes.css` más una entrada en `THEMES`
  (`lib/theme.svelte.ts`).

## 2. Colores y roles

Todos los colores son variables CSS de `web/src/styles/themes.css`. Ningún componente lleva
colores fijos (la única excepción es el lienzo de uPlot, que los lee de las mismas variables
con `lib/colors.ts`).

Valores del tema default (Ethereon):

| Variable | Valor | Rol |
|---|---|---|
| `--bg` + `--bg-image` | `#0d0f14` + brillo menta al 5 % arriba a la derecha | Fondo de la ventana |
| `--sidebar` | `#11141a` | Sidebar y statusline |
| `--surface-1` | `#161a21` | Paneles y tarjetas |
| `--surface-2` | `#11141a` | Lo que flota: menús, cajón, paleta, diálogos, toasts (con `--pop-shadow`) |
| `--surface-3` | `#1c212a` | Campos, botones, pistas de barras |
| `--sel` | `#1c212a` | Elemento elegido (ítem activo, fila seleccionada) |
| `--hover` | blanco al 4,5 % | Fondo al pasar el mouse |
| `--line` / `--line-strong` | `#242a35` / `#323a48` | Bordes de 1 px: separación / hover y popups |
| `--control` | `#646f82` | Contorno de casillas e interruptores (3,2:1 sobre `--surface-3`) |
| `--text` / `--text-2` | `#e7e9ee` / `#9aa3b2` | Texto principal (14:1) y secundario (6,9:1) |
| `--text-3` | `#687183` | **Solo metadatos**: unidades, "hace 2 min", placeholders (3,5:1) |
| `--accent` | `#6ee7b7` | Menta: foco, selección, marca, botón principal, último punto de una sparkline |

**Estados** — siempre color + ícono + palabra (`components/StateBadge.svelte`), nunca color solo:

| Variable | Valor | Ícono | Ejemplos |
|---|---|---|---|
| `--ok` | `#6ee7b7` | círculo con tilde | En línea, Andando, Midiendo |
| `--warn` | `#fbbf24` | triángulo | Reiniciando, Sin configurar, temperatura alta |
| `--crit` | `#f87171` | octógono | Sin respuesta, Con errores |
| `--info` | `#60a5fa` | i | Conectando, Arrancando |
| `--off` | `#7d8696` | círculo con raya | Apagado, Detenida |

Como en Ethereon, "ok" es el mismo menta del acento: el estado se distingue por el ícono y la
palabra. Los chips pueden llevar estado (`.chip.ok/.warn/.crit/.info`: texto y borde del color).

**Series categóricas**, en este orden fijo y sin reciclar (el color sigue a la entidad, no a
su posición; una novena serie va a "Otros"):

| Variable | Valor | Base (tokyonight) |
|---|---|---|
| `--s1` | `#6e96ea` | `#7aa2f7` azul |
| `--s2` | `#df8147` | `#ff9e64` naranja |
| `--s3` | `#9978d1` | `#bb9af7` violeta |
| `--s4` | `#2db5a4` | `#73daca` verde agua |
| `--s5` | `#c1953f` | `#e6c384` ocre |
| `--s6` | `#b7617e` | `#d27e99` rosa viejo |
| `--s7` | `#14a7bf` | `#2ac3de` celeste |
| `--s-other` | `#7d8696` | `#a9b1d6` otros |

Los tonos de tokyonight son pasteles muy claros: el validador de la skill `dataviz` los
rechaza sobre fondo oscuro (luminosidad fuera de la banda 0,48–0,70 y croma bajo en verde
agua, ocre y gris; el gris y el celeste no se distinguen con protanopía). Se bajaron a OKLCH
L 0,60–0,70 con C ≥ 0,115 conservando el tono; así pasan los cinco chequeos contra
`--surface-1` y `--surface-3` de cada tema oscuro (separación CVD entre vecinos ≥ 9,8, visión
normal ≥ 17, contraste ≥ 3:1; revalidado para Ethereon, Neovim, Tokyo Night, Nord y
Catppuccin; Nord aclara `--s6` a `#c66d8b` para llegar a 3:1). Las series son las mismas en
todos los temas: un gráfico se lee igual con cualquiera.
"Otros" queda gris a propósito y fuera de la validación. Los textos nunca van en color de
serie: el color lo lleva la marca (línea, cuadradito de la leyenda) al lado del texto.

`--grid` (`#1f242d`) para la grilla de los gráficos: un paso apenas visible sobre el panel.

## 3. Tipografía

Inter Variable para el texto y Geist Mono Variable para números, IPs, comandos, ids y la
statusline. Las dos van incluidas en el binario (solo los subconjuntos latin y latin-ext,
`styles/fonts.css`), sin red.

| Uso | Tamaño | Peso |
|---|---|---|
| Título de página | 19 px | 650 |
| Título de panel / cajón | 13–14 px | 600 |
| Texto | 13,5 px | 400–550 |
| Etiqueta de sección | 11 px mayúsculas, espaciado 0,06 em | 600 |
| Valor de un tile | 26 px mono tabular | 500 |
| Mono (tablas, IPs) | 12,5 px | 400 |
| Statusline | 11,5 px mono | 400 |

Todo número que se actualiza en vivo usa `font-variant-numeric: tabular-nums` (clase `.num`)
para que no baile. La unidad va al lado del valor en `--text-3` ("240 W", "$ 1.234"); los
números con formato es-AR (coma decimal, punto de miles) desde `lib/format.ts`.

## 4. Componentes

- **Stat tile** (`StatTile`): etiqueta chica (subrayado punteado si tiene tooltip), valor
  grande mono con la unidad tenue, delta con texto y un puntito de color ("+8 % vs. la
  anterior"), subtítulo y sparkline de 24 px sin ejes. Skeleton solo en la primera carga;
  si el dato es viejo, se atenúa y dice "hace 2 min".
- **Sparkline** (`Sparkline`): línea de 1,5 px en `--text-2`, el último punto en el acento con
  un anillo del color del panel, huecos donde no hay datos, umbral punteado opcional.
- **Gráfico** (`TimeChart`, uPlot): líneas de 2 px, lavado del 10 % solo en la serie
  principal, columnas de hasta 24 px con punta redondeada (30 d, 12 m), grilla de 1 px,
  crosshair con tooltip (fecha y valor de cada serie con su cuadradito), leyenda arriba
  desde dos series, umbral como línea punteada con etiqueta. Una sola escala Y: si dos
  medidas tienen unidades distintas, van en dos gráficos. Se actualiza con `setData`, sin
  recrearse.
- **Meter** (`Meter`): barra fina; el relleno lleva la severidad (acento, amarillo desde 80 %,
  rojo desde 92 %), marca punteada opcional (el tope del subsidio).
- **Barra segmentada** (RAM): partes proporcionales con 2 px de separación, extremos
  redondeados, leyenda con nombre, bytes y porcentaje.
- **Banner** (`Banner`): error o aviso dentro del panel que falló, con "Reintentar".
- **Vacío** (`Empty`): explica qué falta y lleva adonde se arregla (casi siempre Settings).
- **StateBadge**: ícono + palabra en el color del estado.
- **Cajón** (`Drawer`): formularios a la derecha sobre un velo. Pie con Borrar a la izquierda
  y Cancelar / Guardar a la derecha. Esc cierra; el foco entra y vuelve.
- **Confirm**: modal propio; rojo si borra algo.
- **Botones** (`.btn`, como en Ethereon): 32 px, fondo `--surface-3`, borde `--line`; al pasar
  el mouse suben 1 px con una sombra corta y al apretar se hunden (escala 0,97). El principal
  es menta con un resplandor del mismo color y un brillo que lo cruza al pasar el mouse.
- **Campos**: 34 px, fondo `--surface-3`, borde `--line` (`--line-strong` al pasar el mouse),
  foco con borde de acento y anillo del 22 %. Casillas de 18 px con radio 5 y tilde que entra
  con un rebote.
- **Select**, **Switch**, **Seg**: los de Ethereon. Seg marca la opción elegida con una
  pastilla de panel con borde; Switch de 34×20 con el pulgar que rebota y se estira al apretar.
- **Campo de Settings** (`SettingField`): se dibuja según `Field.Type` (text, number, bool,
  select, secret, list, duration, bytes, url). Etiqueta + (?) con el `Help` del backend como
  tooltip, y el mismo texto abajo del campo (el tooltip nunca es el único lugar). Chip
  "Requiere reinicio" si `Restart`. Un punto de acento marca los cambios sin guardar. Los
  secretos son de solo escritura: "Guardado. Escribí para reemplazar."
- **Tarjeta de app**: logo de 36 px (o la inicial), nombre, descripción de un renglón,
  estado, tipo y puertos. Toda la tarjeta es el link (se abre en otra pestaña); el lápiz
  queda por encima y siempre visible en bajo contraste. Sin link: misma tarjeta, sin
  acción, con la razón en el tooltip.
- **Tooltips** (`lib/tooltip.ts`): cada `title` se convierte en uno propio que sale a los
  450 ms con el mouse quieto o enseguida con el foco del teclado.
- **Paleta** (Ctrl+K): buscador con grupos (Secciones, Equipos, Apps, Settings, Tema), flechas
  y Enter; ignora tildes.
- **Lista virtual** (`VirtualList`): renglones de alto fijo, dibuja solo lo visible (procesos).

## 5. Layout

Como un editor: sidebar a la izquierda, contenido, statusline abajo.

- **Sidebar** (208 px, 52 px achicada): logo, "Buscar Ctrl K", las secciones según los
  `modules` de `/api/core/info` (Resumen, Energía → Facturas, Equipos, Apps y, cuando
  existan, Hogar, Red, Logs, Alertas) y abajo Settings y el botón de achicar, que no cambia
  de lugar entre estados. Achicada, los íconos quedan en la misma posición. El ítem activo
  lleva fondo `--sel`, ícono en acento y una línea de acento de 2 px pegada al borde izquierdo
  (`inset` como en Ethereon; además de `aria-current="page"`). Las pestañas de Settings, igual.
- **Contenido**: máximo 1480 px, 20–24 px de margen. Encabezado de página con título,
  subtítulo y a la derecha los controles (equipo, rango de tiempo). Grillas con
  `auto-fit`/`auto-fill`.
- **Statusline** (24 px, mono, segmentos con borde de 1 px): punto + "En vivo" /
  "Conectando…" / "Reconectando…", latencia del stream, hora del último dato (en amarillo y
  con "hace…" si pasan 30 s), y a la derecha el host y la versión.
- **URLs**: hash (`#/energia/facturas`, `#/equipos/hub`, `#/settings/power`). Cada vista y
  cada equipo tiene su link; el server sirve siempre `index.html`.

## 5b. Movimiento

Corto (≤ 200 ms) y en 0 con `prefers-reduced-motion` (todo pasa por `lib/motion.ts` y una
regla global en `base.css`).

| Qué | Cómo |
|---|---|
| Cambiar de vista | sube 4 px y aparece (160 ms) |
| Cajón | entra desde la derecha (180 ms) |
| Diálogos, desplegables, paleta | crecen desde 97 % (120 ms) |
| Datos en vivo | sin animación: el número cambia en su lugar, el gráfico se redibuja con `setData` |
| Meter | el ancho transiciona 300 ms (es un dato, no adorno) |
| Statusline reconectando | el punto rojo parpadea |

## 6. Profundidad

Como en Ethereon: los paneles no tienen sombra; la profundidad sale de las superficies
(`--bg` → `--sidebar` → `--surface-1` → `--surface-3`) y de los bordes de 1 px. Lo que flota
(menús, diálogos, cajón, paleta, toasts, tooltips) usa `--surface-2` con `--line-strong` y
`--pop-shadow` (sombra larga y difusa), más un velo oscuro detrás si es modal. Radios: 10 px
los paneles, 7 px los controles.

## 7. Hacer y no hacer

- Hacer: estados con color, ícono y palabra a la vez.
- Hacer: errores como banner dentro del panel que falló, con "Reintentar"; el resto de la
  página sigue andando.
- Hacer: vacíos que dicen qué falta y llevan a Settings.
- Hacer: dato viejo atenuado con "hace 2 min"; huecos en los gráficos donde no hubo datos
  (nunca ceros inventados).
- Hacer: skeleton solo en la primera carga; al recargar se ven los datos anteriores.
- Hacer: tooltips en todo lo que no sea obvio, y en cada campo de Settings.
- No hacer: colores fijos en componentes; textos en color de serie; doble eje Y; gráficos
  de torta o adornos; animaciones largas; acciones destructivas que aparecen solo con hover.
- No hacer: datos personales en el mock (nombres, IPs reales, tailnet). Se usan
  `192.0.2.x`, `198.51.100.x` y `example.ts.net`.

## 8. Comportamiento responsive

Pensado para escritorio, usable en un celular por Tailscale. Las grillas de tiles y tarjetas
se acomodan solas (`auto-fit`, 180–300 px). Debajo de 1000 px los paneles de a dos pasan a
una columna; debajo de 760 px las pestañas de Settings van arriba en fila y la sidebar queda
siempre achicada a íconos (en escritorio se achica con el botón de abajo y se recuerda).

## 8b. Logo

`docs/brand/mark.svg`: disco grafito `#2a2d33`, ojo crema `#ece6d6` con el párpado de arriba
plano e inclinado, iris `#121317` tapado por el párpado, pupila menta `#6ee7b7` (el acento) y
reflejo crema: mira de reojo. No se cambian la forma ni los colores, tampoco con el tema
claro. `components/Logo.svelte` es el mismo SVG inline (id de `clipPath` único por instancia);
`web/public/favicon.svg` es una copia del archivo. Lockups con el wordmark en paths para fondo
oscuro y claro, la imagen social y la captura del README, en `docs/brand/`.

## 9. Guía para agentes

- Antes de tocar la UI: leer este archivo y `web/src/styles/themes.css`.
- Datos: los tipos del contrato están en `web/src/lib/types.ts` y siguen a los handlers de Go
  (`docs/PLAN.md`); si cambia uno, cambian los tres: Go, `types.ts` y el mock. Para trabajar sin backend: `npm run dev:mock` (o `VITE_MOCK=1 npm run dev`);
  el mock (`web/src/lib/mock/`) responde todo `/api/...` y simula el SSE. En la consola,
  `__sentinelMock.drop(8000)` corta el stream para probar la reconexión.
- En vivo: una sola conexión SSE (`lib/stream.svelte.ts`); cada vista se suscribe a los
  topics exactos que usa mientras está abierta (`subscribe` devuelve el cleanup para un
  `$effect`). `hosts.live.<id>` para el resumen de cada equipo; `hosts.detail.<id>` solo con el detalle
  de ese equipo abierto (el server se lo pide al agente solo si hay alguien suscripto).
- Cargas: `resource()` de `lib/resource.svelte.ts` (estado, error, recarga, refresco).
- Gráficos: antes de sumar uno, la skill `dataviz`; para controles, la skill `ui-details`.
- Antes de dar algo por terminado: `npm run check` (sin errores ni warnings) y
  `npm run build`.

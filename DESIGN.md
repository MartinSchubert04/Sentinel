# DESIGN.md

El sistema de diseño de la interfaz de Sentinel. Formato:
[awesome-design-md](https://github.com/VoltAgent/awesome-design-md) (nueve secciones), como el
de Ethereon. Leelo antes de tocar la UI (`web/`).

## 1. Tema visual y atmósfera

Un monitor de la casa con alma de Neovim: sobrio, oscuro, denso, todo en mono, como una
terminal moderna. Es de la familia de Ethereon con su tema Neovim: negro casi puro, grises
neutros y el blanco como acento (lo activo, el foco, el botón principal). La base son los
grises; el color se usa con intención (estados, series de los gráficos, logos de las apps, el
acento si el usuario elige otro), no de adorno. Lo que importa son los números y los estados.
Referencias: Ethereon (tema Neovim), Neovim con lualine, NvimTree y Telescope.

- **Densidad:** alta. Paneles como ventanas de un split (borde de 1 px, radio chico, sin
  sombra), renglones de 24–26 px, tablas como un buffer.
- **Voz:** castellano rioplatense, literal, sin metáforas. "Guardar", "Apagado",
  "Reintentar", "Faltan 42 kWh para pasar el tope del subsidio". Las etiquetas cortas usan el
  término de IT en inglés cuando es el que se usa ("Online", "Ack", "Cores"): ver §1b.
- **Sin atajos estilo vim.** El único atajo es Ctrl+K (buscar y saltar a secciones, hosts,
  apps y pestañas de Settings).
- **Temas:** el default es "Neovim" (el tema Neovim de Ethereon). Opcionales: Ethereon (el
  default de Ethereon, grises fríos), Tokyo Night (el de las primeras versiones), Nord y
  Catppuccin (paletas de Ethereon). Se eligen en Settings → Theme o con Ctrl+K
  ("Theme: …") y se guardan en `localStorage` (`sentinel.theme`): es una preferencia del
  navegador, no del server. Un tema es solo un bloque de variables en
  `web/src/styles/themes.css` más una entrada en `THEMES` (`lib/theme.svelte.ts`).
- **Acento:** blanco por defecto, como en Ethereon (el `--accent-white` de cada tema). En
  Settings → Theme se elige otro: presets Blanco, Menta, Azul, Ámbar, Violeta y Rojo, o
  un color libre (`input type=color`). Se guarda en `localStorage` (`sentinel.accent`) y
  `lib/accent.svelte.ts` lo escribe en `<html>` como `--accent` y `--accent-ink` (casi negro o
  casi blanco, el que contraste más), así sirve con cualquier tema. Las derivadas
  (`--accent-hover`, `--accent-muted`, `--accent-line`, `--ring`) salen solas de `--accent`.

## 1b. Terminología

Las frases van en castellano rioplatense; las etiquetas cortas usan el término de IT o de
monitoreo en inglés cuando es el que se usa de verdad y queda más corto o más claro (como lo
diría un sysadmin argentino).

- **Etiquetas cortas** (estados, chips, botones, encabezados de columna, nombres de KPI,
  filtros, segmentos de la statusline, algunas secciones): el préstamo si es el término real
  ("Ack", "Online", "Cores"). Mayúscula inicial como cualquier etiqueta ("Firing", "Warn").
- **Frases** (subtítulos, ayudas, `Help` de los settings, tooltips, vacíos, errores, toasts):
  castellano rioplatense, con los préstamos adentro cuando hace falta ("el host está offline
  hace 5 min", "hacé ack para que deje de avisar", "Ack quitado").
- **Dominio local, en castellano**: energía, factura, subsidio, tarifa, enchufe, potencia,
  consumo, hogar, Edenor y ENRE. En Hogar también los estados de Home Assistant (que tiene su
  propia traducción). En Energía, "equipo" sigue siendo lo que consume (heladera, PC).
- **Lo que ya es corto y natural se queda**: Buscar, Canales, Reglas, Red, Discos, Procesos,
  Memoria, Sensores, Umbral, Estado, Abiertas, Historial, Fabricante, Conexiones.
- **No cambia lo que es contrato**: claves de API, ids de settings, tablas, topics y valores
  de estado (`firing`, `silenced`, `acknowledged`; `#/red/dispositivos`, `#/settings/apariencia`).
- Los textos que vienen del backend (títulos y ayudas de las reglas, `Label` y `Help` de los
  settings, mensajes de los avisos) siguen el mismo criterio, y el mock los copia igual
  (`alerts-fixture.json` es la salida del server).

### Inglés

`core.language` (Settings → General → Idioma) pasa la interfaz y las notificaciones a inglés.
El código se escribe en castellano y el texto en castellano es la clave:

- **UI**: `tr("Guardar")`, `tr("Hace {0}", x)` (`web/src/lib/i18n.ts`) buscan en
  `web/src/lib/i18n/en.json`. Un texto que no está ahí sale en castellano.
- **Lo que manda el server** (títulos de alertas y hallazgos, `Label` y `Help` de los
  settings, errores): la UI lo traduce al recibirlo (`trDeep` en `api.ts` y en el stream) con
  `web/src/lib/i18n/api-en.json`. Las claves son textos exactos o formatos de fmt
  (`"Disco casi lleno en %s"`); el inglés puede reordenar con `%[2]s`. Los logs no se traducen.
- **Notificaciones**: `core.T` / `core.Tf` usan el mismo `api-en.json` (embebido en `web`).
- **Textos nuevos**: si se agrega o se cambia un texto en castellano, se agrega o se cambia su
  clave en el JSON que corresponde. El mock tiene los suyos aparte (`lib/mock/en.json`), y
  `?lang=en` en el mock elige el idioma sin pasar por Settings.
- El idioma lo elige el server; el navegador lo guarda en `localStorage` para arrancar sin
  esperar y recarga la página si no coincide. Los números y fechas siguen el idioma
  (`es-AR` / `en-US`).

| Antes | Ahora | Dónde |
|---|---|---|
| Reconocer / Reconocida / Quitar reconocida | Ack / Acked / Unack | Alertas |
| Silenciar / Silenciada / Quitar silencio | Mute… / Muted / Unmute | Alertas |
| Disparada / Resuelta | Firing / Resolved | Alertas, filtros, avisos ("Resolved: …") |
| "para" (duración de la regla) | For | Reglas |
| Horario silencioso (Silencio desde/hasta) | Quiet hours (desde/hasta) | Canales |
| Severidad: Info / Aviso / Crítica | Severity: Info / Warn / Critical | Alertas, avisos ("[Critical] …") |
| Severidad mínima | Min severity | Canales |
| Sin atender | firing | Cuentas de alertas |
| En línea / Sin respuesta | Online / Offline | Hosts, Red, enchufes, reglas |
| Conectado / Desconectado (dispositivos de la red) | Online / Offline | Red |
| Andando / Detenida / Reiniciando / Con errores / Arrancando / En pausa / Desconocido | Running / Stopped / Restarting / Unhealthy / Starting / Paused / Unknown | Apps, containers |
| Conectada / Desconectada (interfaz) | Up / Down | Detalle del host |
| En vivo / conectando… / reconectando… / últ | Live / connecting… / reconnecting… / last | Statusline, Energía, Logs |
| versión nueva · recargar | update · reload | Statusline |
| Equipos (sección, ruta `#/equipos`) | Hosts (`#/hosts`; `#/equipos/…` redirige) | Navegación, Settings, frases |
| Núcleos / Carga / Encendido hace | Cores / Load / Uptime | Detalle del host |
| Contenedor(es) / Caché / Comprometida | Container(s) / Cache / Commit | Detalle del host, Apps, Logs |
| Bajada / Subida, Red ↓ / Red ↑ | RX / TX (host, interfaces, containers); Down / Up (router) | Detalle del host, Red |
| Temperatura / Ventilador (etiqueta corta) | Temp / Fan | Hosts, tiles, regla "Temp alta" |
| Lectura / Escritura (discos) | Read / Write | Detalle del host |
| Nivel / Fuente / Unidad (facetas y detalle) | Level / Source / Unit | Logs (igual que las claves de búsqueda) |
| Advertencia (histograma) | Warn | Logs |
| Nivel mínimo / Nivel del log / Avisos / Errores | Min level / Log level / Warn / Error | Settings |
| Seguir (volver al final) | Follow | Logs |
| Dispositivos (pestaña, columna) | Devices / Device | Red |
| Puerto / Puertos abiertos / Escanear puertos | Port / Open ports / Port scan | Red, Apps |
| Apariencia (pestaña) / Tema | Theme | Settings, paleta ("Theme: Nord") |
| Toda la casa (suma de los enchufes) | Total medido | Energía (selector, "Ahora", total de "Por equipo"); toda la casa es la factura |
| No responde (dispositivo de HA) | Offline | Hogar |
| Actualizar / Al día / Actualizando / Falló (agente) | Update / Up to date / Updating / Failed ("Update a v1.2.1", "Update all", "Update manual") | Detalle del host, Hosts, Settings → Hosts |

## 2. Colores y roles

Todos los colores son variables CSS de `web/src/styles/themes.css`. Ningún componente lleva
colores fijos (la única excepción es el lienzo de uPlot, que los lee de las mismas variables
con `lib/colors.ts`).

Valores del tema default (Neovim):

| Variable | Valor | Rol |
|---|---|---|
| `--bg` | `#0c0c0c` | Fondo de la ventana (el buffer) |
| `--sidebar` | `#0f0f0f` | El árbol de la izquierda |
| `--surface-1` | `#121212` | Paneles (ventanas) y la statusline |
| `--surface-2` | `#141414` | Lo que flota: menús, cajón, paleta, diálogos, toasts (con `--pop-shadow`) |
| `--surface-3` | `#1b1b1b` | Campos, botones, segmentos b/y/z de la statusline |
| `--sel` | `#1f1f1f` | CursorLine: fila con el cursor, ítem activo |
| `--hover` | blanco al 4,5 % | Fondo al pasar el mouse |
| `--line` / `--line-strong` | `#262626` / `#3a3a3a` | Bordes de 1 px: separación / hover y popups |
| `--control` | `#6a6a6a` | Contorno de casillas e interruptores (3:1 sobre `--surface-3`) |
| `--text` / `--text-2` | `#d4d4d4` / `#9a9a9a` | Texto principal y secundario |
| `--text-3` | `#6a6a6a` | **Solo metadatos**: unidades, "hace 2 min", placeholders |
| `--accent-white` → `--accent` | `#e4e4e4` | El blanco: activo, foco, selección, botón principal, modo de la statusline, último punto de una sparkline |

**Estados** — siempre color + ícono + palabra (`components/StateBadge.svelte`), nunca color solo:

| Variable | Valor | Ícono | Ejemplos |
|---|---|---|---|
| `--ok` | `#98c379` | círculo con tilde | Online, Running, Midiendo |
| `--warn` | `#d9bc6e` | triángulo | Restarting, Sin configurar, temperatura alta |
| `--crit` | `#e06c75` | octógono | Offline, Unhealthy |
| `--info` | `#7aa2c8` | i | Conectando, Starting |
| `--off` | `#7a7a7a` | círculo con raya | Apagado, Stopped |

El verde es solo de "ok", nunca del acento. Los chips pueden llevar estado
(`.chip.ok/.warn/.crit/.info`: texto y borde del color) o el acento (`.chip.accent`).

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

`--grid` (`#1c1c1c`) para la grilla de los gráficos: un paso apenas visible sobre el panel.

## 3. Tipografía

Como el tema Neovim de Ethereon, la interfaz es mono: JetBrains Mono Variable (`--mono`, y
`--font` apunta a ella) en datos, encabezados, navegación, tablas y controles. Inter
Variable (`--sans`) solo donde hay que leer texto corrido: párrafos (`<p>`), ayudas de los
campos, tooltips, avisos y la clase `.prose`. Las dos van incluidas en el binario (solo los
subconjuntos latin y latin-ext, `styles/fonts.css`), sin red. Sin ligaduras.

| Uso | Tamaño | Peso |
|---|---|---|
| Título de página | 15 px | 700 |
| Título de panel (winbar) | 12,5 px | 650 |
| Texto base | 12,5 px | 400–550 |
| Párrafos, ayudas (sans) | 12–13 px | 400 |
| Etiqueta de sección y de KPI | 10,5–11 px mayúsculas, espaciado 0,08 em | 600 |
| Encabezado de tabla | 11 px mayúsculas, `--text-3` | 500 |
| Valor de un KPI | 21 px tabular | 600 |
| Statusline | 11,5 px | 400–700 |

Todo número que se actualiza en vivo usa `font-variant-numeric: tabular-nums` (clase `.num`)
para que no baile. La unidad va al lado del valor en `--text-3` ("240 W", "$ 1.234"); los
números con formato es-AR (coma decimal, punto de miles) desde `lib/format.ts`.

## 4. Componentes

- **Panel** (`.panel` + `.panel-head` + `.panel-body`): una ventana de un split. Borde de 1 px
  `--line`, radio de 3 px, sin sombra. El encabezado es un winbar de 32 px: ícono tenue,
  título, cuenta en `--text-3` y acciones (`.btn.sm.ghost`) a la derecha.
- **Section** (`components/Section.svelte`): el mismo panel como componente, al estilo del
  Section de Ethereon: ícono en un cuadradito con `--accent-muted`, título, resumen y
  acciones; con `id` se abre y cierra (se recuerda). Para las vistas nuevas.
- **Stat tile** (`StatTile`, KPI): compacto. Etiqueta de 10,5 px en mayúsculas apagadas
  (subrayado punteado si tiene tooltip), valor mono de 21 px con la unidad tenue, delta con
  texto y un puntito de color ("+8 % vs. la anterior"), subtítulo y sparkline de 20 px sin
  ejes. Skeleton solo en la primera carga;
  si el dato es viejo, se atenúa y dice "hace 2 min".
- **Sparkline** (`Sparkline`): línea de 1,5 px en `--text-2`, el último punto en el acento con
  un anillo del color del panel, huecos donde no hay datos, umbral punteado opcional.
- **Tabla** (`table.data`): como un buffer. Renglones de 24 px sin líneas entre filas,
  encabezado en mayúsculas `--text-3`, la fila con el mouse (o `.cursor` /
  `aria-selected="true"`) en `--sel` como la CursorLine, con la línea de acento a la izquierda
  si está elegida. `.zebra` suma un rayado sutil. Las listas virtuales (procesos, logs)
  siguen la misma regla.
- **Gráfico** (`TimeChart`, uPlot): ejes y etiquetas en mono, líneas de 2 px, lavado del 10 % solo en la serie
  principal, columnas de hasta 24 px con punta redondeada (30 d, 12 m), grilla de 1 px,
  crosshair con tooltip (fecha y valor de cada serie con su cuadradito), leyenda arriba
  desde dos series, umbral como línea punteada con etiqueta. Una sola escala Y: si dos
  medidas tienen unidades distintas, van en dos gráficos. Se actualiza con `setData`, sin
  recrearse. Un promedio con su máximo (Energía en 30 d y 12 m) lleva el máximo como banda
  tenue del color de la serie (`band`), del promedio hasta el máximo. Si un panel tiene más de
  una vista (Energía: Líneas, Barras, Tabla), un `.btn.sm.ghost` arriba a la derecha las
  recorre mostrando el ícono y el nombre de la siguiente; la elegida se recuerda por rango.
- **Meter** (`Meter`): barra fina; el relleno lleva la severidad (acento, amarillo desde 80 %,
  rojo desde 92 %), marca punteada opcional (el tope del subsidio).
- **Barra segmentada** (RAM): partes proporcionales con 2 px de separación, extremos
  rectos, leyenda con nombre, bytes y porcentaje.
- **Banner** (`Banner`): error o aviso dentro del panel que falló, con "Reintentar".
- **Vacío** (`Empty`): como un buffer vacío de Neovim, una columna de `~` tenue a la
  izquierda; explica qué falta y lleva adonde se arregla (casi siempre Settings).
- **StateBadge**: ícono + palabra en el color del estado.
- **Cajón** (`Drawer`): formularios a la derecha sobre un velo. Pie con Borrar a la izquierda
  y Cancelar / Guardar a la derecha. Esc cierra; el foco entra y vuelve.
- **Confirm**: modal propio; rojo si borra algo.
- **Botones** (`.btn`): 28 px (24 el `.sm`), mono 12 px, fondo `--surface-3`, borde `--line`;
  al pasar el mouse fondo `--sel` y borde `--line-strong`, al apretar se hunden (escala 0,97).
  El principal es del acento (blanco) con el texto en `--accent-ink`, sin brillo ni sombra.
- **Campos**: 30 px, fondo `--surface-3`, borde `--line` (`--line-strong` al pasar el mouse),
  foco con borde `--accent-line` y anillo de 2 px `--ring`. Casillas de 16 px con radio 2 y
  tilde (en la tinta del acento) que entra con un rebote.
- **Select**, **Switch**, **Seg**: los de Ethereon, más bajos (28–30 px). Seg marca la opción
  elegida con una pastilla de panel con borde; Switch de 34×20 con el pulgar que rebota.
- **Chip**: 18 px, radio 2 px, mono 11 px. Sin pastillas redondas: medidores, barras y filtros
  también van con radio chico.
- **Campo de Settings** (`SettingField`): se dibuja según `Field.Type` (text, number, bool,
  select, secret, list, duration, bytes, url). Etiqueta + (?) con el `Help` del backend como
  tooltip, y el mismo texto abajo del campo (el tooltip nunca es el único lugar). Chip
  "Requiere reinicio" si `Restart`. Un punto de acento marca los cambios sin guardar. Los
  secretos son de solo escritura: "Guardado. Escribí para reemplazar."
- **Tarjeta de app**: logo de 36 px (o la inicial), nombre, descripción de hasta dos renglones,
  estado, tipo y puertos. Toda la tarjeta es el link (se abre en otra pestaña); el lápiz
  queda por encima y siempre visible en bajo contraste. Sin link: misma tarjeta, sin
  acción, con la razón en el tooltip.
- **Tooltips** (`lib/tooltip.ts`): cada `title` se convierte en uno propio que sale a los
  450 ms con el mouse quieto o enseguida con el foco del teclado.
- **Paleta** (Ctrl+K): como Telescope (o el QuickOpen de Ethereon). Una ventana para escribir
  con "> " y la cuenta (12/39), otra con los resultados, cada una con su título sobre el
  borde; grupos (Secciones, Hosts, Apps, Settings, Theme), el elegido como CursorLine con la
  línea de acento, flechas y Enter; ignora tildes.
- **Lista virtual** (`VirtualList`): renglones de alto fijo, dibuja solo lo visible (procesos).

## 5. Layout

Como Neovim: el árbol a la izquierda, las ventanas al medio, la statusline abajo.

- **Sidebar** (216 px, 44 px achicada) como NvimTree: arriba la raíz (logo, "sentinel" y el
  host), "Buscar… Ctrl K", la etiqueta SECCIONES y las secciones según los `modules` de
  `/api/core/info` (Resumen, Energía → Facturas, Hosts, Hogar, Apps, Red, Logs, Alertas);
  abajo Settings y el botón de achicar. Renglones de 26 px; los hijos cuelgan con una guía
  (├ / └). El activo, como en Ethereon: fondo `--sel`, línea de acento de 2 px pegada al
  borde izquierdo, ícono en acento, texto en negrita y `aria-current="page"`. A la derecha,
  cuentas chicas (`lib/navcounts.svelte.ts`): hosts online ("3/4", rojo si falta alguno)
  y apps con problemas ("3!" en amarillo); cualquier vista pone la suya con `setNavCount`.
  Las pestañas de Settings son un árbol chico con el mismo activo.
- **Contenido**: máximo 1480 px, 14–16 px de margen. Encabezado de página con título,
  subtítulo y a la derecha los controles (host, rango de tiempo). Grillas con
  `auto-fit`/`auto-fill`.
- **Statusline** (22 px, mono) como lualine, con bloques de color y sin glifos de Nerd Font:
  a la izquierda el modo (la sección actual en mayúsculas sobre el acento: RESUMEN, HOSTS),
  la ruta (`~/hosts/hub`) sobre `--surface-3`, la latencia del stream y la hora del último
  dato (en amarillo y con "hace…" si pasan 30 s); a la derecha el host, la versión y el estado
  en vivo (punto verde "live", azul "connecting…", y el bloque entero en rojo con el punto
  parpadeando si se cortó: "reconnecting…"). El modo sale de `NAV`: las secciones nuevas aparecen solas.
- **URLs**: hash (`#/energia/facturas`, `#/hosts/hub`, `#/settings/power`). Cada vista y
  cada host tiene su link; el server sirve siempre `index.html`. Los alias obvios
  (`#/facturas`, `#/alerts`, `#/settings/theme`, `#/equipos/…`) se reescriben a la ruta real
  (`lib/router.svelte.ts`). Al cambiar de ruta el contenido arranca arriba y Atrás vuelve al
  scroll que tenía (`lib/scroll.ts`).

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
| Statusline reconectando | el bloque se pone rojo y el punto parpadea |

## 6. Profundidad

Como en el tema Neovim de Ethereon: los paneles no tienen sombra; la profundidad sale de las
superficies (`--bg` → `--sidebar` → `--surface-1` → `--surface-3`) y de los bordes de 1 px.
Lo que flota (menús, diálogos, cajón, paleta, toasts, tooltips) usa `--surface-2` con
`--line-strong` y `--pop-shadow`, más un velo oscuro detrás si es modal. Radios chicos:
3 px los paneles, 2 px los controles y los chips (solo el Switch y los puntos de estado son
redondos).

## 7. Hacer y no hacer

- Hacer: estados con color, ícono y palabra a la vez.
- Hacer: mono para todo lo que es dato o navegación; la sans solo para frases largas.
- No hacer: cards flotantes con sombra, pastillas redondas, KPIs gigantes, el acento como
  adorno (va en lo activo, el foco y la acción principal).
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
plano e inclinado, iris `#121317` tapado por el párpado, pupila menta `#6ee7b7` (fija, no sigue al acento) y
reflejo crema: mira de reojo. No se cambian la forma ni los colores, tampoco con el tema
claro. `components/Logo.svelte` es el mismo SVG inline (id de `clipPath` único por instancia);
`web/public/favicon.svg` es una copia del archivo. Lockups con el wordmark en paths para fondo
oscuro y claro, la imagen social y la captura del README, en `docs/brand/`.

## 9. Guía para agentes

- Antes de tocar la UI: leer este archivo y `web/src/styles/themes.css`.
- Datos: los tipos del contrato están en `web/src/lib/types.ts` y siguen a los handlers de Go
  (`docs/PLAN.md`); si cambia uno, cambian los tres: Go, `types.ts` y el mock. Para trabajar sin backend: `npm run dev:mock` (o `VITE_MOCK=1 npm run dev`);
  el mock (`web/src/lib/mock/`) responde todo `/api/...` y simula el SSE. Para capturas,
  `?theme=nord&accent=mint` elige tema y acento y `?palette` abre la paleta (solo en el mock). En la consola,
  `__sentinelMock.drop(8000)` corta el stream para probar la reconexión.
- En vivo: una sola conexión SSE (`lib/stream.svelte.ts`); cada vista se suscribe a los
  topics exactos que usa mientras está abierta (`subscribe` devuelve el cleanup para un
  `$effect`). `hosts.live.<id>` para el resumen de cada host; `hosts.detail.<id>` solo con el detalle
  de ese host abierto (el server se lo pide al agente solo si hay alguien suscripto).
- Cargas: `resource()` de `lib/resource.svelte.ts` (estado, error, recarga, refresco).
- Gráficos: antes de sumar uno, la skill `dataviz`; para controles, la skill `ui-details`.
- Antes de dar algo por terminado: `npm run check` (sin errores ni warnings) y
  `npm run build`.

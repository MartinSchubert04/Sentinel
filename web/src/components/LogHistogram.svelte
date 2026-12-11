<script lang="ts">
  // Histograma de volumen de logs: columnas apiladas por nivel (de abajo hacia arriba debug,
  // info, advertencia, error), con los colores de estado y 2 px de separación entre partes y
  // entre columnas. Arrastrar (o hacer clic en una columna) elige un rango. Los intervalos sin
  // datos (antes de la línea más vieja guardada) quedan vacíos, no en cero.
  import { LEVEL_GROUPS } from "../lib/logs";
  import { num, clock, hourMin, day } from "../lib/format";
  import type { LogHistogram } from "../lib/types";
  import { tr } from "../lib/i18n";

  let {
    data,
    height = 112,
    onselect,
  }: {
    data: LogHistogram;
    height?: number;
    /** Rango elegido, en ms. */
    onselect: (from: number, to: number) => void;
  } = $props();

  const PAD_L = 44;
  const PAD_B = 18;
  const PAD_T = 6;
  let width = $state(600);

  // Por columna: cantidad por grupo (debug, info, warn, error) o null si no hay datos.
  const cols = $derived(
    data.points.map((p) => {
      if (!p.n) return null;
      return LEVEL_GROUPS.map((g) => g.levels.reduce((a, lv) => a + (p.n![data.levels.indexOf(lv)] ?? 0), 0));
    }),
  );
  const maxY = $derived(Math.max(1, ...cols.map((c) => (c ? c.reduce((a, b) => a + b, 0) : 0))));
  const totals = $derived(LEVEL_GROUPS.map((_, gi) => cols.reduce((a, c) => a + (c ? c[gi] : 0), 0)));
  const plotW = $derived(Math.max(10, width - PAD_L));
  const plotH = $derived(height - PAD_B - PAD_T);
  const slot = $derived(plotW / Math.max(1, cols.length));
  const barW = $derived(Math.max(1, slot - 2));
  const y = (v: number) => PAD_T + plotH - (v / niceMax) * plotH;

  // Escala Y redondeada: 1, 2, 5 × 10^n.
  const niceMax = $derived.by(() => {
    const p = 10 ** Math.floor(Math.log10(maxY));
    for (const m of [1, 2, 5, 10]) if (m * p >= maxY) return m * p;
    return 10 * p;
  });
  const yTicks = $derived([0, niceMax / 2, niceMax]);

  const spanMs = $derived(data.to - data.from);
  const fmtX = (t: number) => (spanMs <= 2 * 3600_000 ? hourMin(t) : spanMs <= 2 * 86400_000 ? hourMin(t) : day(t));
  const xTicks = $derived.by(() => {
    const n = Math.max(2, Math.floor(plotW / 90));
    const every = Math.max(1, Math.ceil(cols.length / n));
    return data.points.map((p, i) => ({ i, t: p.t })).filter((p) => p.i % every === 0);
  });

  const stepText = $derived.by(() => {
    const s = data.step;
    if (s < 60_000) return `${s / 1000} s`;
    if (s < 3600_000) return `${s / 60_000} min`;
    if (s < 86400_000) return `${s / 3600_000} h`;
    return "1 día";
  });

  // ---------- puntero: hover y selección ----------
  let hover = $state<number | null>(null);
  let drag = $state<{ a: number; b: number } | null>(null);
  let svg: SVGSVGElement;

  function idxAt(e: PointerEvent): number {
    const r = svg.getBoundingClientRect();
    const x = e.clientX - r.left - PAD_L;
    return Math.max(0, Math.min(cols.length - 1, Math.floor(x / slot)));
  }
  function down(e: PointerEvent) {
    if (e.button !== 0) return;
    svg.setPointerCapture(e.pointerId);
    const i = idxAt(e);
    drag = { a: i, b: i };
  }
  function move(e: PointerEvent) {
    const i = idxAt(e);
    hover = i;
    if (drag) drag.b = i;
  }
  function up() {
    if (!drag) return;
    const lo = Math.min(drag.a, drag.b);
    const hi = Math.max(drag.a, drag.b);
    drag = null;
    const from = data.points[lo].t;
    const to = Math.min(data.to, data.points[hi].t + data.step - 1);
    onselect(Math.max(from, data.from), to);
  }

  const tip = $derived.by(() => {
    if (hover == null || !data.points[hover]) return null;
    const p = data.points[hover];
    const c = cols[hover];
    const left = PAD_L + hover * slot + slot / 2;
    const t0 = p.t;
    const t1 = p.t + data.step;
    const range = spanMs > 2 * 86400_000 ? `${day(t0)} ${hourMin(t0)} – ${hourMin(t1)}` : `${data.step < 60_000 ? clock(t0) : hourMin(t0)} – ${data.step < 60_000 ? clock(t1) : hourMin(t1)}`;
    return { left, range, c, total: c ? c.reduce((a, b) => a + b, 0) : null };
  });

  function onKey(e: KeyboardEvent) {
    if (e.key === "ArrowRight" || e.key === "ArrowLeft") {
      e.preventDefault();
      hover = Math.max(0, Math.min(cols.length - 1, (hover ?? (e.key === "ArrowRight" ? -1 : cols.length)) + (e.key === "ArrowRight" ? 1 : -1)));
    } else if (e.key === "Enter" && hover != null) {
      onselect(Math.max(data.points[hover].t, data.from), Math.min(data.to, data.points[hover].t + data.step - 1));
    }
  }
</script>

<div class="hist">
  <ul class="legend" aria-label={tr("Niveles")}>
    {#each LEVEL_GROUPS as g, gi (g.id)}
      <li><span class="key" style="background: var({g.color})"></span>{g.label}<span class="n num">{num(totals[gi])}</span></li>
    {/each}
    <li class="step">{tr("cada {0} · arrastrá para elegir un rango", stepText)}</li>
  </ul>
  <div class="plot" bind:clientWidth={width} style="height: {height}px">
    <svg
      bind:this={svg}
      {width}
      {height}
      role="slider"
      tabindex="0"
      aria-label="Líneas de log por intervalo. Flechas para recorrer, Enter para filtrar ese intervalo."
      aria-valuemin={0}
      aria-valuemax={Math.max(0, cols.length - 1)}
      aria-valuenow={hover ?? 0}
      aria-valuetext={tip ? `${tip.range}: ${tip.total == null ? tr("sin datos") : num(tip.total) + tr(" líneas")}` : undefined}
      onpointerdown={down}
      onpointermove={move}
      onpointerup={up}
      onpointerleave={() => !drag && (hover = null)}
      onkeydown={onKey}
      onblur={() => (hover = null)}
    >
      {#each yTicks as v (v)}
        <line class="grid" x1={PAD_L} x2={width} y1={Math.round(y(v)) + 0.5} y2={Math.round(y(v)) + 0.5} />
        <text class="ax" x={PAD_L - 6} y={y(v) + 3.5} text-anchor="end">{num(v)}</text>
      {/each}
      {#each cols as c, i (i)}
        {#if c}
          {@const x = PAD_L + i * slot + (slot - barW) / 2}
          {@const total = c.reduce((a, b) => a + b, 0)}
          {#if total > 0}
            {@const segs = c.map((v, gi) => ({ v, gi })).filter((s) => s.v > 0)}
            {#each segs as s, k (s.gi)}
              {@const below = segs.slice(0, k).reduce((a, x) => a + x.v, 0)}
              {@const y1 = y(below)}
              {@const y0 = y(below + s.v)}
              {@const gap = k > 0 && y1 - y0 > 3 ? 2 : 0}
              <rect x={x} y={y0} width={barW} height={Math.max(1, y1 - y0 - gap)} rx={k === segs.length - 1 && barW > 4 ? 1.5 : 0} fill="var({LEVEL_GROUPS[s.gi].color})" class:dim={hover != null && hover !== i && !drag} />
            {/each}
          {/if}
        {/if}
      {/each}
      {#if drag}
        {@const lo = Math.min(drag.a, drag.b)}
        {@const hi = Math.max(drag.a, drag.b)}
        <rect class="sel" x={PAD_L + lo * slot} y={PAD_T} width={(hi - lo + 1) * slot} height={plotH} />
      {/if}
      <line class="base" x1={PAD_L} x2={width} y1={PAD_T + plotH + 0.5} y2={PAD_T + plotH + 0.5} />
      {#each xTicks as tk (tk.i)}
        <text class="ax" x={PAD_L + tk.i * slot + slot / 2} y={height - 4} text-anchor="middle">{fmtX(tk.t)}</text>
      {/each}
    </svg>
    {#if tip && !drag}
      <div class="tip" style="left: {tip.left}px" class:flip={tip.left > width - 170} aria-hidden="true">
        <div class="t">{tip.range}</div>
        {#if tip.c}
          {#each [...LEVEL_GROUPS].reverse() as g (g.id)}
            {@const v = tip.c[LEVEL_GROUPS.indexOf(g)]}
            <div class="row"><span class="key" style="background: var({g.color})"></span><span class="l">{g.label}</span><span class="v">{num(v)}</span></div>
          {/each}
        {:else}
          <div class="row"><span class="l">{tr("Sin datos guardados")}</span></div>
        {/if}
      </div>
    {/if}
  </div>
</div>

<style>
  .hist {
    position: relative;
  }
  .legend {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 4px 14px;
    list-style: none;
    margin: 0 0 6px;
    padding: 0;
    font-size: 12px;
    color: var(--text-2);
  }
  .legend li {
    display: flex;
    align-items: center;
    gap: 6px;
  }
  .legend .n {
    color: var(--text);
    font-family: var(--mono);
    font-size: 11.5px;
  }
  .legend .step {
    margin-left: auto;
    color: var(--text-3);
  }
  .key {
    width: 8px;
    height: 8px;
    border-radius: 2px;
    flex: none;
  }
  .plot {
    position: relative;
    width: 100%;
  }
  svg {
    display: block;
    cursor: crosshair;
    touch-action: none;
    user-select: none;
    border-radius: var(--radius-sm);
  }
  svg:focus-visible {
    outline: 2px solid var(--accent);
    outline-offset: 2px;
  }
  .grid {
    stroke: var(--grid);
    stroke-width: 1;
  }
  .base {
    stroke: var(--line-strong);
    stroke-width: 1;
  }
  .ax {
    fill: var(--text-2);
    font-family: var(--mono);
    font-size: 10.5px;
  }
  rect.dim {
    opacity: 0.55;
  }
  .sel {
    fill: var(--accent);
    fill-opacity: 0.12;
    stroke: var(--accent);
    stroke-width: 1;
  }
  .tip {
    position: absolute;
    top: 0;
    transform: translateX(10px);
    z-index: 5;
    min-width: 150px;
    padding: 7px 9px;
    background: var(--surface-3);
    border: 1px solid var(--line-strong);
    border-radius: var(--radius-sm);
    font-size: 12px;
    pointer-events: none;
  }
  .tip.flip {
    transform: translateX(calc(-100% - 10px));
  }
  .t {
    color: var(--text-2);
    margin-bottom: 4px;
    font-family: var(--mono);
    font-size: 11.5px;
  }
  .row {
    display: flex;
    align-items: center;
    gap: 7px;
    line-height: 1.6;
  }
  .row .l {
    flex: 1;
    color: var(--text-2);
  }
  .row .v {
    font-family: var(--mono);
    font-variant-numeric: tabular-nums;
    color: var(--text);
  }
</style>

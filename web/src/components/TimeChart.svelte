<script lang="ts" module>
  export interface ChartSeries {
    label: string;
    /** Variable CSS del color, por ejemplo "--s1". */
    color: string;
    /** Lavado del 10 % debajo de la línea (solo para la serie principal). */
    fill?: boolean;
    /** Techo de la serie anterior (el máximo de un promedio): línea fina tenue y una banda
     *  hasta la serie anterior. Va inmediatamente después de ella. */
    band?: boolean;
  }
</script>

<script lang="ts">
  import { tr } from "../lib/i18n";
  // Serie temporal con uPlot. Las actualizaciones en vivo usan setData (sin recrear ni
  // parpadear); se recrea solo si cambian las series. Crosshair + tooltip, umbral como
  // línea punteada, huecos donde no hay datos. Una sola escala Y (nunca doble eje).
  import uPlot from "uplot";
  import { onDestroy, onMount } from "svelte";
  import { alpha, cssVar } from "../lib/colors";
  import { day, hourMin, monthShort, clock } from "../lib/format";
  import { theme } from "../lib/theme.svelte";

  let {
    x,
    ys,
    series,
    height = 220,
    kind = "line",
    fmtY,
    fmtTip,
    fmtX,
    threshold,
    yMin = 0,
    yMax,
    unit,
    label,
    xRange,
  }: {
    /** Tiempos en ms. */
    x: number[];
    ys: (number | null)[][];
    series: ChartSeries[];
    height?: number;
    kind?: "line" | "bars";
    /** Formato de las marcas del eje Y (cortas). */
    fmtY: (v: number) => string;
    /** Formato del valor en el tooltip (con unidad). */
    fmtTip?: (v: number) => string;
    /** Formato de la fecha del tooltip. */
    fmtX?: (ms: number) => string;
    threshold?: { value: number; label: string } | null;
    yMin?: number;
    yMax?: number;
    /** Unidad del eje Y, arriba a la izquierda. */
    unit?: string;
    label: string;
    /** Eje X fijo en [desde, hasta] (ms), por ejemplo los últimos 15 minutos en vivo. */
    xRange?: [number, number];
  } = $props();

  let box: HTMLDivElement;
  let tip: HTMLDivElement;
  let chart: uPlot | null = null;
  let ro: ResizeObserver | null = null;
  let sig = "";
  let hover = $state<{ left: number; top: number; t: string; rows: { label: string; color: string; v: string }[] } | null>(null);

  const xSec = $derived(x.map((t) => t / 1000));

  // Etiquetas del eje X según lo que abarca el gráfico (no lo que hay entre dos marcas):
  // segundos solo si dura menos de 2 minutos, HH:MM hasta 2 días, día hasta 70, si no el mes.
  function axisX(u: uPlot, splits: (number | null)[]): (string | null)[] {
    const d = u.data[0] as number[];
    const lo = u.scales.x.min ?? d[0];
    const hi = u.scales.x.max ?? d[d.length - 1];
    const span = (hi - lo) * 1000;
    return splits.map((s) => (s == null ? null : span < 120_000 ? clock(s * 1000) : span <= 2 * 86400_000 ? hourMin(s * 1000) : span <= 70 * 86400_000 ? day(s * 1000) : monthShort(s * 1000)));
  }

  // Con columnas, el eje es por categorías: una marca por columna (salteando si no entran),
  // así cada etiqueta queda debajo de su columna y no se repite.
  function barSplits(u: uPlot): number[] {
    const d = u.data[0] as number[];
    if (!d.length) return [];
    const w = u.bbox.width / devicePixelRatio;
    const k = Math.max(1, Math.ceil(d.length / Math.max(1, Math.floor(w / 56))));
    return d.filter((_, i) => (d.length - 1 - i) % k === 0);
  }

  // uPlot centra cada etiqueta en su marca: la que cae cerca del borde (la última de las 24 h,
  // por ejemplo) se cortaba. Las que no entran enteras en el lienzo no se escriben (la marca
  // queda).
  let measure: CanvasRenderingContext2D | null = null;
  function fitX(font: string) {
    return (u: uPlot, splits: number[]): (number | null)[] => {
      measure ??= document.createElement("canvas").getContext("2d");
      if (!measure || !splits.length) return splits;
      measure.font = font;
      const labels = axisX(u, splits);
      const left = u.bbox.left / devicePixelRatio;
      return splits.map((s, i) => {
        const half = measure!.measureText(labels[i] ?? "").width / 2;
        const at = left + u.valToPos(s, "x");
        return at - half < 0 || at + half > u.width ? null : s;
      });
    };
  }

  let xr: [number, number] | undefined = undefined;
  $effect(() => {
    xr = xRange;
  });

  function build() {
    chart?.destroy();
    const text2 = cssVar("--text-2");
    const grid = cssVar("--grid");
    const surface = cssVar("--surface-1");
    const thColor = cssVar("--warn");
    const font = `11px ${cssVar("--mono") || "monospace"}`;
    const bars = kind === "bars" ? uPlot.paths.bars!({ size: [0.62, 24], radius: [0.18, 0], gap: 2 }) : undefined;

    const opts: uPlot.Options = {
      width: Math.max(100, box.clientWidth),
      height,
      legend: { show: false },
      padding: [14, 8, 0, 0],
      cursor: {
        x: true,
        y: false,
        points: { size: 8, width: 2, stroke: surface, fill: (u, i) => (u.series[i].stroke as () => string)() },
        drag: { x: false, y: false },
      },
      scales: {
        // Con columnas, medio paso de aire a cada lado para que la primera y la última no se corten.
        x:
          kind === "bars"
            ? {
                time: true,
                range: (u, lo, hi) => {
                  const d = u.data[0] as number[];
                  const step = d.length > 1 ? d[1] - d[0] : 86400;
                  return [lo - step / 2, hi + step / 2];
                },
              }
            : { time: true, range: (_u, lo, hi) => (xr ? [xr[0] / 1000, xr[1] / 1000] : [lo, hi]) },
        y: {
          range: (_u, lo, hi) => {
            let top = Math.max(hi, threshold?.value ?? -Infinity, yMax ?? -Infinity);
            const bot = Math.min(yMin, lo);
            if (!isFinite(top) || top <= bot) top = bot + 1;
            return [bot, top + (top - bot) * 0.08];
          },
        },
      },
      axes: [
        {
          stroke: text2,
          font,
          grid: { show: false },
          ticks: { show: true, stroke: grid, width: 1, size: 4 },
          values: axisX,
          splits: kind === "bars" ? barSplits : undefined,
          filter: fitX(font),
          space: 70,
        },
        {
          stroke: text2,
          font,
          grid: { stroke: grid, width: 1 },
          ticks: { show: false },
          values: (_u, s) => s.map(fmtY),
          size: 56,
          space: 36,
        },
      ],
      series: [
        {},
        ...series.map((s) => {
          const c = cssVar(s.color);
          return {
            label: s.label,
            stroke: s.band ? alpha(c, 0.55) : c,
            width: s.band ? 1 : 2,
            fill: kind === "bars" ? c : s.fill && !s.band ? alpha(c, 0.1) : undefined,
            paths: bars,
            points: { show: false },
            spanGaps: false,
          } satisfies uPlot.Series;
        }),
      ],
      // La banda va del techo (índice i + 1 en uPlot) a la serie anterior (i).
      bands: series.flatMap((s, i) => (s.band && i > 0 ? [{ series: [i + 1, i] as [number, number], fill: alpha(cssVar(s.color), 0.13) }] : [])),
      hooks: {
        draw: [
          (u) => {
            if (!threshold) return;
            const ctx = u.ctx;
            const y = Math.round(u.valToPos(threshold.value, "y", true)) + 0.5;
            ctx.save();
            ctx.strokeStyle = thColor;
            ctx.globalAlpha = 0.75;
            ctx.lineWidth = devicePixelRatio;
            ctx.setLineDash([4 * devicePixelRatio, 4 * devicePixelRatio]);
            ctx.beginPath();
            ctx.moveTo(u.bbox.left, y);
            ctx.lineTo(u.bbox.left + u.bbox.width, y);
            ctx.stroke();
            ctx.setLineDash([]);
            ctx.globalAlpha = 1;
            ctx.fillStyle = text2;
            ctx.font = `${11 * devicePixelRatio}px ${cssVar("--font")}`;
            ctx.textAlign = "right";
            ctx.fillText(threshold.label, u.bbox.left + u.bbox.width - 4 * devicePixelRatio, y - 5 * devicePixelRatio);
            ctx.restore();
          },
        ],
        setCursor: [
          (u) => {
            const i = u.cursor.idx;
            if (i == null || u.cursor.left == null || u.cursor.left < 0) {
              hover = null;
              return;
            }
            const t = (u.data[0][i] as number) * 1000;
            const rows = series.map((s, k) => {
              const v = u.data[k + 1][i];
              return { label: s.label, color: `var(${s.color})`, v: v == null ? tr("Sin datos") : (fmtTip ?? fmtY)(v as number) };
            });
            const left = u.cursor.left + u.bbox.left / devicePixelRatio;
            hover = { left, top: u.cursor.top ?? 0, t: (fmtX ?? clock)(t), rows };
          },
        ],
      },
    };
    chart = new uPlot(opts, [xSec, ...ys] as uPlot.AlignedData, box);
    sig = series.map((s) => s.label + s.color + (s.band ? "^" : "")).join("|") + kind + height + (threshold?.value ?? "") + theme.id;
  }

  onMount(() => {
    build();
    ro = new ResizeObserver(() => chart?.setSize({ width: Math.max(100, box.clientWidth), height }));
    ro.observe(box);
  });

  onDestroy(() => {
    ro?.disconnect();
    chart?.destroy();
  });

  $effect(() => {
    const data = [xSec, ...ys] as uPlot.AlignedData;
    // Con otro tema se redibuja: los colores del canvas salen de las variables CSS.
    const s = series.map((s) => s.label + s.color + (s.band ? "^" : "")).join("|") + kind + height + (threshold?.value ?? "") + theme.id;
    if (!chart) return;
    if (s !== sig) build();
    else chart.setData(data);
  });

  const tipX = $derived.by(() => {
    if (!hover || !box) return 0;
    const w = tip?.offsetWidth ?? 160;
    return hover.left + 14 + w > box.clientWidth ? hover.left - 14 - w : hover.left + 14;
  });
</script>

{#if series.length > 1}
  <ul class="legend" aria-label="Series">
    {#each series as s (s.label)}
      <li><span class="key" class:bar={kind === "bars"} class:band={s.band} style="--c: var({s.color})"></span>{s.label}</li>
    {/each}
  </ul>
{/if}
<div class="chart" role="img" aria-label={label} style="height: {height}px">
  {#if unit}<span class="yunit">{unit}</span>{/if}
  <div bind:this={box} class="plot"></div>
  <div bind:this={tip} class="tip" class:show={!!hover} style="left: {tipX}px; top: {Math.max(0, (hover?.top ?? 0) - 10)}px" aria-hidden="true">
    {#if hover}
      <div class="t">{hover.t}</div>
      {#each hover.rows as r (r.label)}
        <div class="row"><span class="key" style="background: {r.color}"></span><span class="l">{r.label}</span><span class="v">{r.v}</span></div>
      {/each}
    {/if}
  </div>
</div>

<style>
  .chart {
    position: relative;
    width: 100%;
  }
  .yunit {
    position: absolute;
    top: -6px;
    left: 0;
    width: 50px;
    text-align: right;
    font-family: var(--mono);
    font-size: 11px;
    color: var(--text-2);
  }
  .plot {
    width: 100%;
    height: 100%;
  }
  .legend {
    display: flex;
    flex-wrap: wrap;
    gap: 4px 14px;
    list-style: none;
    margin: 0 0 8px;
    padding: 0;
    font-size: 12px;
    color: var(--text-2);
  }
  .legend li {
    display: flex;
    align-items: center;
    gap: 6px;
  }
  .key {
    width: 12px;
    height: 2px;
    border-radius: 1px;
    flex: none;
  }
  .legend .key {
    background: var(--c);
  }
  .legend .key.band {
    height: 8px;
    border-radius: 2px;
    opacity: 0.4;
  }
  .key.bar {
    width: 8px;
    height: 8px;
    border-radius: 2px;
  }
  .tip {
    position: absolute;
    z-index: 5;
    min-width: 150px;
    padding: 7px 9px;
    background: var(--surface-3);
    border: 1px solid var(--line-strong);
    border-radius: var(--radius-sm);
    font-size: 12px;
    pointer-events: none;
    opacity: 0;
    transition: opacity 0.08s;
  }
  .tip.show {
    opacity: 1;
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
  .row .key {
    width: 8px;
    height: 8px;
    border-radius: 2px;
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

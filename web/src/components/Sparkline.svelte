<script lang="ts">
  // Sparkline sin ejes (24 px). Línea en el tono de fondo, el último punto en el acento.
  // Los null cortan la línea (sin datos = hueco, no cero). Umbral opcional como punteada.
  import { tr } from "../lib/i18n";
  let {
    values,
    height = 24,
    min,
    max,
    threshold,
    label,
  }: { values: (number | null)[]; height?: number; min?: number; max?: number; threshold?: number; label?: string } = $props();

  const W = 100;
  const geo = $derived.by(() => {
    const nums = values.filter((v): v is number => v != null && isFinite(v));
    if (nums.length < 2) return null;
    let lo = min ?? Math.min(...nums);
    let hi = max ?? Math.max(...nums);
    if (threshold != null) hi = Math.max(hi, threshold);
    if (hi - lo < 1e-9) {
      hi += 1;
      lo -= 1;
    }
    const pad = 2;
    const y = (v: number) => pad + (height - 2 * pad) * (1 - (v - lo) / (hi - lo));
    const x = (i: number) => (i / (values.length - 1)) * W;
    let d = "";
    let pen = false;
    values.forEach((v, i) => {
      if (v == null || !isFinite(v)) {
        pen = false;
        return;
      }
      d += `${pen ? "L" : "M"}${x(i).toFixed(2)} ${y(v).toFixed(2)}`;
      pen = true;
    });
    let li = values.length - 1;
    while (li >= 0 && values[li] == null) li--;
    return { d, last: li >= 0 ? { x: x(li), y: y(values[li] as number) } : null, th: threshold != null ? y(threshold) : null };
  });
</script>

<div class="spark" style="height: {height}px" role="img" aria-label={label ?? tr("Tendencia")}>
  {#if geo}
    <svg viewBox="0 0 {W} {height}" preserveAspectRatio="none" width="100%" height={height}>
      {#if geo.th != null}
        <line x1="0" x2={W} y1={geo.th} y2={geo.th} class="th" vector-effect="non-scaling-stroke" />
      {/if}
      <path d={geo.d} vector-effect="non-scaling-stroke" />
    </svg>
    {#if geo.last}
      <span class="dot" style="left: {geo.last.x}%; top: {geo.last.y}px"></span>
    {/if}
  {/if}
</div>

<style>
  .spark {
    position: relative;
    width: 100%;
  }
  svg {
    display: block;
    overflow: visible;
  }
  path {
    fill: none;
    stroke: var(--text-2);
    stroke-width: 1.5;
    stroke-linejoin: round;
    stroke-linecap: round;
    opacity: 0.8;
  }
  .th {
    stroke: var(--warn);
    stroke-width: 1;
    stroke-dasharray: 3 3;
    opacity: 0.7;
  }
  .dot {
    position: absolute;
    width: 6px;
    height: 6px;
    margin: -3px 0 0 -3px;
    border-radius: 50%;
    background: var(--accent);
    box-shadow: 0 0 0 2px var(--surface-1);
  }
</style>

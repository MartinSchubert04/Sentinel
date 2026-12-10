<script lang="ts">
  // Barra de uso (RAM, disco, base). El relleno lleva la severidad: acento, amarillo, rojo.
  let {
    value,
    max = 100,
    warn = 0.8,
    crit = 0.92,
    mark,
    label,
    height = 6,
  }: { value: number | null; max?: number; warn?: number; crit?: number; mark?: number; label?: string; height?: number } = $props();

  const f = $derived(value == null || !max ? 0 : Math.max(0, Math.min(1, value / max)));
  const tone = $derived(f >= crit ? "crit" : f >= warn ? "warn" : "ok");
</script>

<div
  class="meter"
  style="height: {height}px"
  role="meter"
  aria-valuemin={0}
  aria-valuemax={max}
  aria-valuenow={value ?? 0}
  aria-label={label}
>
  <span class="fill {tone}" style="width: {f * 100}%"></span>
  {#if mark != null && max}
    <span class="mark" style="left: {Math.min(100, (mark / max) * 100)}%"></span>
  {/if}
</div>

<style>
  .meter {
    position: relative;
    width: 100%;
    background: var(--surface-3);
    border-radius: 999px;
    overflow: hidden;
  }
  .fill {
    position: absolute;
    inset: 0 auto 0 0;
    border-radius: 999px;
    transition: width 0.3s ease;
  }
  .ok {
    background: color-mix(in srgb, var(--accent) 80%, var(--surface-3));
  }
  .warn {
    background: var(--warn);
  }
  .crit {
    background: var(--crit);
  }
  .mark {
    position: absolute;
    top: 0;
    bottom: 0;
    width: 0;
    border-left: 1px dashed var(--text);
    opacity: 0.6;
  }
</style>

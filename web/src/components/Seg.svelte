<script lang="ts" generics="T">
  // Control segmentado (rangos de tiempo, filtros cortos). Flechas para moverse.
  let {
    value = $bindable(),
    options,
    onchange,
    label,
  }: { value: T; options: { value: T; label: string; title?: string }[]; onchange?: (v: T) => void; label?: string } = $props();

  function set(v: T) {
    value = v;
    onchange?.(v);
  }

  function onKey(e: KeyboardEvent) {
    const i = options.findIndex((o) => o.value === value);
    let n = -1;
    if (e.key === "ArrowRight") n = (i + 1) % options.length;
    else if (e.key === "ArrowLeft") n = (i - 1 + options.length) % options.length;
    if (n < 0) return;
    e.preventDefault();
    set(options[n].value);
    ((e.currentTarget as HTMLElement).children[n] as HTMLElement)?.focus();
  }
</script>

<div class="seg" role="radiogroup" aria-label={label} tabindex="-1" onkeydown={onKey}>
  {#each options as o (o.value)}
    <button
      type="button"
      role="radio"
      aria-checked={o.value === value}
      tabindex={o.value === value ? 0 : -1}
      title={o.title}
      onclick={() => set(o.value)}>{o.label}</button
    >
  {/each}
</div>

<style>
  /* Como el Seg de Ethereon: la opción elegida es una pastilla de panel con borde. */
  .seg {
    display: inline-flex;
    height: 28px;
    padding: 2px;
    gap: 2px;
    background: var(--surface-3);
    border: 1px solid var(--line);
    border-radius: var(--radius-sm);
  }
  button {
    padding: 0 10px;
    border-radius: calc(var(--radius-sm) - 2px);
    font-size: 12px;
    font-weight: 550;
    color: var(--text-2);
    white-space: nowrap;
    transition:
      background 0.15s,
      color 0.15s,
      box-shadow 0.15s;
  }
  button:hover {
    color: var(--text);
  }
  button[aria-checked="true"] {
    color: var(--text);
    background: var(--surface-1);
    box-shadow: 0 0 0 1px var(--line-strong);
  }
  button:focus-visible {
    outline-offset: 0;
  }
  /* En un celular, botones más angostos: si no, el selector se sale de la pantalla. */
  @media (max-width: 420px) {
    button {
      padding: 0 6px;
    }
  }
</style>

<script lang="ts">
  // Interruptor (en vez de una casilla). Clic en todo el renglón, Espacio o Enter.
  import type { Snippet } from "svelte";

  let {
    checked = $bindable(false),
    onchange,
    disabled = false,
    id,
    label,
    children,
  }: { checked?: boolean; onchange?: (v: boolean) => void; disabled?: boolean; id?: string; label?: string; children?: Snippet } = $props();

  function toggle() {
    if (disabled) return;
    checked = !checked;
    onchange?.(checked);
  }
</script>

<button type="button" {id} class="switch-row" role="switch" aria-checked={checked} aria-label={label} {disabled} onclick={toggle}>
  <span class="track" class:on={checked}><span class="thumb"></span></span>
  {#if children}<span class="text">{@render children()}</span>{/if}
</button>

<style>
  .switch-row {
    display: inline-flex;
    align-items: center;
    gap: 9px;
    min-height: 32px;
    text-align: left;
  }
  .switch-row:disabled {
    opacity: 0.5;
  }
  .track {
    position: relative;
    flex: none;
    width: 34px;
    height: 20px;
    border-radius: 999px;
    background: var(--surface-3);
    border: 1px solid var(--control);
    transition:
      background 0.2s,
      border-color 0.2s;
  }
  .track.on {
    background: var(--accent);
    border-color: var(--accent);
  }
  .thumb {
    position: absolute;
    top: 50%;
    left: 2px;
    width: 14px;
    height: 14px;
    border-radius: 50%;
    background: var(--text-2);
    box-shadow: 0 1px 3px rgba(0, 0, 0, 0.35);
    transform: translate(0, -50%);
    transition:
      transform 0.22s cubic-bezier(0.34, 1.56, 0.64, 1),
      background 0.2s,
      width 0.15s;
  }
  .on .thumb {
    transform: translate(14px, -50%);
    background: var(--accent-ink);
  }
  /* Al apretar, el pulgar se estira (como en Ethereon). */
  .switch-row:active .thumb {
    width: 18px;
  }
  .switch-row:active .on .thumb {
    transform: translate(10px, -50%);
  }
  .switch-row:focus-visible {
    outline: none;
  }
  .switch-row:focus-visible .track {
    box-shadow: 0 0 0 3px color-mix(in srgb, var(--accent) 25%, transparent);
  }
  .text {
    color: var(--text);
  }
</style>

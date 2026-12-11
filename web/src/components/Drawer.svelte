<script lang="ts">
  // Panel lateral para formularios. Esc cierra; el foco entra al abrir y vuelve al cerrar.
  import { X } from "@lucide/svelte";
  import type { Snippet } from "svelte";
  import { onMount } from "svelte";
  import { fadeQuick, slideIn, slideOut } from "../lib/motion";
  import { tr } from "../lib/i18n";

  let {
    title,
    onclose,
    children,
    footer,
    width = 480,
  }: { title: string; onclose: () => void; children: Snippet; footer?: Snippet; width?: number } = $props();

  let panel: HTMLElement;
  const opener = document.activeElement as HTMLElement | null;

  onMount(() => {
    (panel.querySelector("input, textarea, button:not(.close)") as HTMLElement | null)?.focus();
    return () => opener?.focus?.();
  });

  function onKey(e: KeyboardEvent) {
    if (e.defaultPrevented || document.querySelector("[role=alertdialog]")) return;
    if (e.key === "Escape") {
      e.preventDefault();
      onclose();
    }
  }
</script>

<svelte:window onkeydown={onKey} />

<div class="scrim" onclick={onclose} role="presentation" transition:fadeQuick></div>
<div
  class="drawer"
  role="dialog"
  aria-modal="true"
  aria-label={title}
  bind:this={panel}
  style="width: min({width}px, calc(100vw - 16px))"
  in:slideIn
  out:slideOut
>
  <header>
    <h2>{title}</h2>
    <button class="icon-btn close" onclick={onclose} title={tr("Cerrar")}><X size={16} /></button>
  </header>
  <div class="body">{@render children()}</div>
  {#if footer}<footer>{@render footer()}</footer>{/if}
</div>

<style>
  .scrim {
    position: fixed;
    inset: 0;
    background: rgba(5, 6, 9, 0.55);
    z-index: 40;
  }
  .drawer {
    position: fixed;
    top: 0;
    right: 0;
    bottom: 0;
    z-index: 41;
    display: flex;
    flex-direction: column;
    background: var(--surface-2);
    border-left: 1px solid var(--line-strong);
    box-shadow: var(--pop-shadow);
  }
  header {
    display: flex;
    align-items: center;
    gap: 8px;
    height: 48px;
    padding: 0 10px 0 16px;
    border-bottom: 1px solid var(--line);
  }
  h2 {
    flex: 1;
    font-size: 14px;
  }
  .body {
    flex: 1;
    overflow: auto;
    padding: 16px;
    display: flex;
    flex-direction: column;
    gap: 14px;
  }
  footer {
    display: flex;
    gap: 8px;
    align-items: center;
    padding: 10px 16px;
    border-top: 1px solid var(--line);
  }
</style>

<script lang="ts" generics="T">
  // Lista virtualizada de alto fijo por renglón: solo dibuja lo que se ve (procesos,
  // contenedores, logs). Sin dependencias.
  import type { Snippet } from "svelte";

  let {
    items,
    rowHeight = 30,
    height = 320,
    overscan = 6,
    key,
    row,
  }: {
    items: T[];
    rowHeight?: number;
    height?: number;
    overscan?: number;
    key: (it: T) => string | number;
    row: Snippet<[T, number]>;
  } = $props();

  let top = $state(0);
  const total = $derived(items.length * rowHeight);
  const start = $derived(Math.max(0, Math.floor(top / rowHeight) - overscan));
  const end = $derived(Math.min(items.length, Math.ceil((top + height) / rowHeight) + overscan));
  const slice = $derived(items.slice(start, end));
</script>

<div class="vl" style="max-height: {height}px" onscroll={(e) => (top = (e.currentTarget as HTMLElement).scrollTop)} role="rowgroup">
  <div style="height: {total}px; position: relative">
    <div style="transform: translateY({start * rowHeight}px)">
      {#each slice as it, i (key(it))}
        <div class="vrow" style="height: {rowHeight}px">{@render row(it, start + i)}</div>
      {/each}
    </div>
  </div>
</div>

<style>
  /* Sin anclaje: cuando la lista se reordena, el navegador seguiría al renglón que se movió y
     el scroll saltaría solo. */
  .vl {
    overflow: auto;
    overflow-anchor: none;
  }
  .vrow {
    overflow: hidden;
  }
</style>

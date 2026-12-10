<script lang="ts" module>
  // Secciones que se pueden cerrar: cuáles quedan cerradas se recuerda en este navegador.
  const KEY = "sentinel.sections.closed";
  function load(): string[] {
    try {
      return JSON.parse(localStorage.getItem(KEY) ?? "[]");
    } catch {
      return [];
    }
  }
  const closed = $state({ ids: load() });
  function persist() {
    try {
      localStorage.setItem(KEY, JSON.stringify(closed.ids));
    } catch {}
  }
</script>

<script lang="ts">
  // Panel con encabezado, como el Section de Ethereon en versión compacta: ícono en un
  // cuadradito con el tinte del acento, título, resumen tenue y acciones a la derecha. Con
  // `id` se abre y cierra con el encabezado (y se recuerda). Es lo mismo que escribir
  // <section class="panel"><div class="panel-head">…, para las vistas nuevas.
  import { ChevronDown } from "@lucide/svelte";
  import type { Component, Snippet } from "svelte";

  let {
    id,
    title,
    sub = "",
    icon: Icon,
    actions,
    flush = false,
    children,
  }: {
    /** Si viene, la sección se puede cerrar. */
    id?: string;
    title: string;
    sub?: string;
    icon?: Component<{ size?: number }>;
    actions?: Snippet;
    /** Sin relleno en el cuerpo (tablas, listas que llegan al borde). */
    flush?: boolean;
    children: Snippet;
  } = $props();

  const open = $derived(!id || !closed.ids.includes(id));

  function toggle() {
    if (!id) return;
    closed.ids = open ? [...closed.ids, id] : closed.ids.filter((x) => x !== id);
    persist();
  }
</script>

<section class="panel sec" class:shut={!open}>
  <div class="panel-head">
    {#if id}
      <button class="toggle" type="button" aria-expanded={open} onclick={toggle}>
        <span class="chev"><ChevronDown size={13} /></span>
        {#if Icon}<span class="ico"><Icon size={13} /></span>{/if}
        <h2>{title}</h2>
        {#if sub}<span class="sub ellipsis">{sub}</span>{/if}
      </button>
    {:else}
      {#if Icon}<span class="ico"><Icon size={13} /></span>{/if}
      <h2>{title}</h2>
      {#if sub}<span class="sub ellipsis">{sub}</span>{/if}
    {/if}
    <span class="grow"></span>
    {#if actions}{@render actions()}{/if}
  </div>
  {#if open}
    <div class:panel-body={!flush}>{@render children()}</div>
  {/if}
</section>

<style>
  .shut .panel-head {
    border-bottom-color: transparent;
    border-radius: var(--radius);
  }
  .toggle {
    display: flex;
    align-items: center;
    gap: 8px;
    min-width: 0;
    text-align: left;
  }
  .ico {
    display: grid;
    place-items: center;
    width: 20px;
    height: 20px;
    flex: none;
    border-radius: var(--radius-sm);
    color: var(--accent);
    background: var(--accent-muted);
  }
  .chev {
    display: grid;
    color: var(--text-3);
    transition: transform 0.16s ease;
  }
  .shut .chev {
    transform: rotate(-90deg);
  }
</style>

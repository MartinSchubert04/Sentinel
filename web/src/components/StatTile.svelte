<script lang="ts">
  // Tile de un número, compacto: etiqueta chica en mayúsculas apagadas, valor mono tabular
  // con la unidad tenue, delta con texto y sparkline de 20 px. Skeleton solo en la primera carga; si el dato es
  // viejo se atenúa y dice desde cuándo.
  import type { Snippet } from "svelte";
  import type { Parts } from "../lib/format";
  import Sparkline from "./Sparkline.svelte";
  import { tr } from "../lib/i18n";

  let {
    label,
    value,
    prefix = false,
    help,
    sub,
    delta,
    spark,
    threshold,
    loading = false,
    stale = "",
    href,
    oneLine = false,
    subTitle,
    big = false,
    children,
  }: {
    label: string;
    value: Parts | null;
    /** La unidad va adelante (plata: "$ 1.234"). */
    prefix?: boolean;
    help?: string;
    sub?: string;
    delta?: { text: string; tone: "good" | "bad" | "neutral" };
    spark?: (number | null)[];
    threshold?: number;
    loading?: boolean;
    stale?: string;
    href?: string;
    /** El subtítulo en un renglón, cortado con "…" (el texto entero va en el tooltip). */
    oneLine?: boolean;
    /** Tooltip del subtítulo (por defecto, con oneLine, el subtítulo mismo). */
    subTitle?: string;
    /** Número grande centrado en el alto de la card (tiles sin sparkline al lado de uno que la tiene). */
    big?: boolean;
    children?: Snippet;
  } = $props();
</script>

<svelte:element this={href ? "a" : "div"} class="tile panel" class:link={!!href} class:big {href}>
  <div class="head">
    <span class="label" title={help}>{label}</span>
    {#if stale}<span class="meta">{stale}</span>{/if}
  </div>
  {#if loading}
    <span class="skeleton" style="height: 22px; width: 60%; margin: 3px 0"></span>
    <span class="skeleton" style="height: 12px; width: 40%"></span>
  {:else}
    <div class="value" class:stale={!!stale}>
      {#if value}
        {#if prefix && value.u}<span class="unit pre">{value.u}</span>{/if}<span class="v">{value.v}</span>{#if !prefix && value.u}<span class="unit">{value.u}</span>{/if}
      {:else}
        <span class="v none">—</span>
      {/if}
    </div>
    {#if delta || sub}
      <div class="foot" class:one={oneLine}>
        {#if delta}<span class="delta {delta.tone}">{delta.text}</span>{/if}
        {#if sub}<span class="sub" class:ellipsis={oneLine} title={subTitle ?? (oneLine ? sub : undefined)}>{sub}</span>{/if}
      </div>
    {/if}
    {#if children}{@render children()}{/if}
    {#if spark}
      <div class="sp"><Sparkline values={spark} {threshold} height={20} label={tr("Tendencia de {0}", label)} /></div>
    {/if}
  {/if}
</svelte:element>

<style>
  .tile {
    min-width: 0;
    display: flex;
    flex-direction: column;
    gap: 1px;
    padding: 8px 12px 9px;
    min-height: 0;
    color: inherit;
    text-decoration: none;
  }
  .tile.link:hover {
    border-color: var(--line-strong);
    background: color-mix(in srgb, var(--sel) 50%, var(--surface-1));
    text-decoration: none;
  }
  .head {
    display: flex;
    align-items: baseline;
    justify-content: space-between;
    gap: 8px;
  }
  .label {
    font-size: 10.5px;
    font-weight: 600;
    letter-spacing: 0.08em;
    text-transform: uppercase;
    color: var(--text-2);
  }
  .label:global([data-tip]) {
    text-decoration: underline dotted var(--text-3);
    text-underline-offset: 3px;
    cursor: help;
  }
  .head .meta {
    font-size: 11px;
  }
  .value {
    display: flex;
    align-items: baseline;
    font-family: var(--mono);
    font-variant-numeric: tabular-nums;
    font-size: 21px;
    font-weight: 600;
    letter-spacing: -0.02em;
    line-height: 1.3;
    white-space: nowrap;
  }
  .value .unit {
    font-size: 12px;
    font-weight: 400;
    margin-left: 4px;
    letter-spacing: 0;
  }
  .value .unit.pre {
    margin: 0 4px 0 0;
  }
  .none {
    color: var(--text-3);
  }
  .foot {
    display: flex;
    flex-wrap: wrap;
    gap: 2px 10px;
    font-size: 11.5px;
  }
  .sub {
    color: var(--text-2);
  }
  .foot.one {
    flex-wrap: nowrap;
    min-width: 0;
  }
  .foot.one .sub {
    min-width: 0;
  }
  .delta {
    font-weight: 550;
    color: var(--text-2);
  }
  .delta.good::before,
  .delta.bad::before {
    content: "";
    display: inline-block;
    width: 6px;
    height: 6px;
    border-radius: 50%;
    margin-right: 5px;
    vertical-align: 1px;
  }
  .delta.good::before {
    background: var(--ok);
  }
  .delta.bad::before {
    background: var(--warn);
  }
  .tile.big .value {
    margin-top: auto;
    font-size: 30px;
    line-height: 1.2;
  }
  .tile.big .value .unit {
    font-size: 15px;
  }
  .tile.big .foot {
    margin-bottom: auto;
    font-size: 12.5px;
  }
  .sp {
    margin-top: auto;
    padding-top: 4px;
  }
</style>

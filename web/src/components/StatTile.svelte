<script lang="ts">
  // Tile de un número: etiqueta chica, valor grande mono tabular con la unidad tenue,
  // delta con texto y sparkline de 24 px. Skeleton solo en la primera carga; si el dato es
  // viejo se atenúa y dice desde cuándo.
  import type { Snippet } from "svelte";
  import type { Parts } from "../lib/format";
  import Sparkline from "./Sparkline.svelte";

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
    children?: Snippet;
  } = $props();
</script>

<svelte:element this={href ? "a" : "div"} class="tile panel" class:link={!!href} {href}>
  <div class="head">
    <span class="label" title={help}>{label}</span>
    {#if stale}<span class="meta">{stale}</span>{/if}
  </div>
  {#if loading}
    <span class="skeleton" style="height: 30px; width: 60%; margin: 4px 0"></span>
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
      <div class="foot">
        {#if delta}<span class="delta {delta.tone}">{delta.text}</span>{/if}
        {#if sub}<span class="sub">{sub}</span>{/if}
      </div>
    {/if}
    {#if children}{@render children()}{/if}
    {#if spark}
      <div class="sp"><Sparkline values={spark} {threshold} label="Tendencia de {label}" /></div>
    {/if}
  {/if}
</svelte:element>

<style>
  .tile {
    display: flex;
    flex-direction: column;
    gap: 2px;
    padding: 12px 14px;
    min-height: 104px;
    color: inherit;
    text-decoration: none;
  }
  .tile.link:hover {
    border-color: var(--line-strong);
    text-decoration: none;
  }
  .head {
    display: flex;
    align-items: baseline;
    justify-content: space-between;
    gap: 8px;
  }
  .label {
    font-size: 12px;
    color: var(--text-2);
    font-weight: 500;
  }
  .label:global([data-tip]) {
    text-decoration: underline dotted var(--text-3);
    text-underline-offset: 3px;
    cursor: help;
  }
  .value {
    display: flex;
    align-items: baseline;
    font-family: var(--mono);
    font-variant-numeric: tabular-nums;
    font-size: 26px;
    font-weight: 500;
    letter-spacing: -0.02em;
    line-height: 1.25;
    white-space: nowrap;
  }
  .value .unit {
    font-size: 14px;
    margin-left: 5px;
    letter-spacing: 0;
  }
  .value .unit.pre {
    margin: 0 5px 0 0;
  }
  .none {
    color: var(--text-3);
  }
  .foot {
    display: flex;
    flex-wrap: wrap;
    gap: 4px 10px;
    font-size: 12px;
  }
  .sub {
    color: var(--text-2);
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
  .sp {
    margin-top: auto;
    padding-top: 6px;
  }
</style>

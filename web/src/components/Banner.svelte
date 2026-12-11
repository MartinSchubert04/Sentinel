<script lang="ts">
  // Error o aviso dentro de un panel, con "Reintentar" si se puede.
  import { OctagonX, TriangleAlert, Info, RotateCw } from "@lucide/svelte";
  import type { Snippet } from "svelte";
  import { tr } from "../lib/i18n";

  let {
    tone = "crit",
    text,
    retry,
    children,
  }: { tone?: "crit" | "warn" | "info"; text?: string; retry?: () => void; children?: Snippet } = $props();
  const Icon = $derived({ crit: OctagonX, warn: TriangleAlert, info: Info }[tone]);
</script>

<div class="banner {tone}" role={tone === "crit" ? "alert" : "status"}>
  <span class="ic"><Icon size={15} /></span>
  <div class="txt">
    {#if text}{text}{/if}
    {#if children}{@render children()}{/if}
  </div>
  {#if retry}
    <button class="btn sm" onclick={retry}><RotateCw size={13} /> {tr("Reintentar")}</button>
  {/if}
</div>

<style>
  .banner {
    display: flex;
    align-items: flex-start;
    gap: 9px;
    padding: 8px 10px;
    border: 1px solid;
    border-radius: var(--radius-sm);
    font-size: 12.5px;
  }
  .ic {
    display: grid;
    place-items: center;
    height: 1lh;
    flex: none;
  }
  .txt {
    font-family: var(--sans);
    flex: 1;
    min-width: 0;
    align-self: center;
  }
  .crit {
    border-color: color-mix(in srgb, var(--crit) 40%, transparent);
    background: color-mix(in srgb, var(--crit) 7%, transparent);
  }
  .crit .ic {
    color: var(--crit);
  }
  .warn {
    border-color: color-mix(in srgb, var(--warn) 40%, transparent);
    background: color-mix(in srgb, var(--warn) 7%, transparent);
  }
  .warn .ic {
    color: var(--warn);
  }
  .info {
    border-color: color-mix(in srgb, var(--info) 35%, transparent);
    background: color-mix(in srgb, var(--info) 6%, transparent);
  }
  .info .ic {
    color: var(--info);
  }
  .btn {
    flex: none;
  }
</style>

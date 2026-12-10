<script lang="ts">
  import { CircleCheck, OctagonX, Info } from "@lucide/svelte";
  import { flip } from "svelte/animate";
  import { toasts } from "../lib/toast.svelte";
  import { fadeQuick } from "../lib/motion";
</script>

<div class="toasts" role="status" aria-live="polite">
  {#each toasts as t (t.id)}
    <div class="toast {t.kind}" transition:fadeQuick animate:flip={{ duration: 150 }}>
      {#if t.kind === "ok"}<CircleCheck size={15} />{:else if t.kind === "crit"}<OctagonX size={15} />{:else}<Info size={15} />{/if}
      <span>{t.text}</span>
    </div>
  {/each}
</div>

<style>
  .toasts {
    position: fixed;
    right: 14px;
    bottom: calc(var(--statusline-h) + 12px);
    z-index: 100;
    display: flex;
    flex-direction: column;
    gap: 6px;
    align-items: flex-end;
    pointer-events: none;
  }
  .toast {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 8px 12px;
    background: var(--surface-2);
    border: 1px solid var(--line-strong);
    border-radius: var(--radius-sm);
    box-shadow: var(--pop-shadow);
    font-size: 12px;
  }
  .ok :global(svg) {
    color: var(--ok);
  }
  .crit :global(svg) {
    color: var(--crit);
  }
  .info :global(svg) {
    color: var(--info);
  }
</style>

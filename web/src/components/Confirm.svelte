<script lang="ts">
  // Modal de confirmación. Enter confirma, Esc cancela.
  import { TriangleAlert, CircleHelp } from "@lucide/svelte";
  import { confirmState as c } from "../lib/confirm.svelte";
  import { fadeQuick, pop } from "../lib/motion";
  import { tr } from "../lib/i18n";

  let ok = $state<HTMLButtonElement>();
  $effect(() => {
    ok?.focus();
  });

  function onKey(e: KeyboardEvent) {
    if (e.key === "Escape") {
      e.preventDefault();
      c.resolve?.(false);
    }
  }
</script>

<svelte:window onkeydown={onKey} />

<div class="scrim" role="presentation" onclick={() => c.resolve?.(false)} transition:fadeQuick></div>
<div class="center">
  <div class="dialog" class:danger={c.danger} role="alertdialog" aria-modal="true" aria-labelledby="confirm-title" transition:pop>
    <div class="icon">
      {#if c.danger}<TriangleAlert size={18} />{:else}<CircleHelp size={18} />{/if}
    </div>
    <div>
      <h3 id="confirm-title">{c.title}</h3>
      {#if c.body}<p class="muted">{c.body}</p>{/if}
    </div>
    <div class="actions">
      <button class="btn" onclick={() => c.resolve?.(false)}>{tr("Cancelar")}</button>
      <button bind:this={ok} class="btn {c.danger ? 'danger solid' : 'primary'}" onclick={() => c.resolve?.(true)}>{c.confirm}</button>
    </div>
  </div>
</div>

<style>
  .scrim {
    position: fixed;
    inset: 0;
    background: rgba(5, 6, 9, 0.6);
    z-index: 75;
  }
  .center {
    position: fixed;
    inset: 0;
    z-index: 76;
    display: grid;
    place-items: center;
    pointer-events: none;
  }
  .dialog {
    pointer-events: auto;
    width: min(420px, calc(100vw - 32px));
    padding: 18px;
    background: var(--surface-2);
    border: 1px solid var(--line-strong);
    border-radius: var(--radius);
    box-shadow: var(--pop-shadow);
    display: grid;
    grid-template-columns: auto 1fr;
    gap: 4px 12px;
  }
  .icon {
    display: grid;
    place-items: center;
    width: 32px;
    height: 32px;
    border-radius: 50%;
    color: var(--accent);
    border: 1px solid color-mix(in srgb, var(--accent) 40%, transparent);
  }
  .danger .icon {
    color: var(--crit);
    border-color: color-mix(in srgb, var(--crit) 40%, transparent);
  }
  h3 {
    margin: 5px 0 4px;
    font-size: 14px;
  }
  p {
    font-size: 13px;
    line-height: 1.5;
  }
  .actions {
    grid-column: 1 / -1;
    display: flex;
    justify-content: flex-end;
    gap: 8px;
    margin-top: 14px;
  }
</style>

<script lang="ts">
  // Ranking con barras horizontales finas de un solo color: el nombre a la izquierda, la barra
  // y el número (en texto, no en la barra) a la derecha.
  import { num } from "../../lib/format";
  import { tr } from "../../lib/i18n";

  let { items, empty = tr("Sin datos"), label }: { items: { label: string; n: number; title?: string; onclick?: () => void }[]; empty?: string; label: string } = $props();
  const max = $derived(Math.max(1, ...items.map((i) => i.n)));
</script>

{#if !items.length}
  <p class="meta none">{empty}</p>
{:else}
  <ul class="bars" aria-label={label}>
    {#each items as it, i (it.label + i)}
      <li title={it.title ?? `${it.label}: ${num(it.n)}`}>
        {#if it.onclick}
          <button class="lbl ellipsis link" onclick={it.onclick}>{it.label}</button>
        {:else}
          <span class="lbl ellipsis">{it.label}</span>
        {/if}
        <span class="track"><span class="fill" style="width: {(it.n / max) * 100}%"></span></span>
        <span class="n num">{num(it.n)}</span>
      </li>
    {/each}
  </ul>
{/if}

<style>
  .bars {
    list-style: none;
    margin: 0;
    padding: 0;
    display: flex;
    flex-direction: column;
    gap: 2px;
  }
  li {
    display: grid;
    grid-template-columns: minmax(0, 1.4fr) minmax(60px, 1fr) 52px;
    align-items: center;
    gap: 10px;
    height: 24px;
    font-size: 12.5px;
  }
  .lbl {
    color: var(--text);
    font-family: var(--mono);
    font-size: 12px;
  }
  .track {
    height: 6px;
    border-radius: 3px;
    background: var(--surface-3);
    overflow: hidden;
  }
  .fill {
    display: block;
    height: 100%;
    min-width: 2px;
    border-radius: 3px;
    background: var(--s1);
  }
  .n {
    text-align: right;
    color: var(--text-2);
  }
  .none {
    margin: 0;
    font-size: 12.5px;
  }
  .link {
    background: none;
    border: 0;
    padding: 0;
    text-align: left;
    cursor: pointer;
    font-family: var(--font);
    font-size: 12.5px;
  }
  .link:hover {
    text-decoration: underline;
  }
</style>

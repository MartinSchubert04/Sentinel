<script lang="ts">
  // Encabezado de página: título (y subtítulo) a la izquierda, controles (rango) a la derecha.
  import type { Snippet } from "svelte";
  let { title, sub, back, children }: { title: string; sub?: string; back?: { href: string; label: string }; children?: Snippet } = $props();
</script>

<header class="page-head">
  <div class="titles">
    {#if back}<a class="back" href={back.href}>{back.label}</a>{/if}
    <h1>{title}</h1>
    {#if sub}<p class="sub">{sub}</p>{/if}
  </div>
  {#if children}<div class="tools">{@render children()}</div>{/if}
</header>

<style>
  .page-head {
    display: flex;
    align-items: flex-end;
    justify-content: space-between;
    flex-wrap: wrap;
    gap: 10px 16px;
    margin-bottom: 16px;
  }
  .titles {
    min-width: 0;
  }
  h1 {
    font-size: 19px;
    font-weight: 650;
  }
  .sub {
    color: var(--text-2);
    font-size: 13px;
    margin-top: 2px;
  }
  .back {
    display: inline-block;
    font-size: 12px;
    color: var(--text-2);
    margin-bottom: 2px;
  }
  .back::before {
    content: "← ";
  }
  .tools {
    display: flex;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;
  }
</style>

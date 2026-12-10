<script lang="ts">
  // Vacío que explica qué falta y lleva adonde se arregla (casi siempre Settings). Como un
  // buffer vacío de Neovim: una columna de ~ a la izquierda y el mensaje al medio.
  import type { Component, Snippet } from "svelte";

  let {
    icon: Icon,
    title,
    text,
    action,
    href,
    children,
  }: { icon?: Component<{ size?: number }>; title: string; text?: string; action?: string; href?: string; children?: Snippet } = $props();
</script>

<div class="empty">
  <span class="tildes" aria-hidden="true">{"~\n".repeat(8)}</span>
  {#if Icon}<span class="ic"><Icon size={20} /></span>{/if}
  <h3>{title}</h3>
  {#if text}<p class="muted prose">{text}</p>{/if}
  {#if children}{@render children()}{/if}
  {#if action && href}<a class="btn sm" {href}>{action}</a>{/if}
</div>

<style>
  .empty {
    position: relative;
    display: flex;
    flex-direction: column;
    align-items: center;
    text-align: center;
    gap: 6px;
    padding: 24px 16px 24px 32px;
    overflow: hidden;
  }
  .tildes {
    position: absolute;
    left: 10px;
    top: 10px;
    bottom: 0;
    font-family: var(--mono);
    line-height: 1.5;
    color: var(--text-3);
    opacity: 0.55;
    white-space: pre;
    pointer-events: none;
    user-select: none;
  }
  .ic {
    display: grid;
    place-items: center;
    width: 32px;
    height: 32px;
    border-radius: var(--radius-sm);
    border: 1px solid var(--line-strong);
    color: var(--text-2);
  }
  h3 {
    font-size: 12.5px;
    font-weight: 650;
  }
  p {
    max-width: 48ch;
    font-size: 12.5px;
  }
  a.btn {
    margin-top: 4px;
    color: var(--text);
    text-decoration: none;
  }
</style>

<script lang="ts">
  // Vacío que explica qué falta y lleva adonde se arregla (casi siempre Settings).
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
  {#if Icon}<span class="ic"><Icon size={20} /></span>{/if}
  <h3>{title}</h3>
  {#if text}<p class="muted">{text}</p>{/if}
  {#if children}{@render children()}{/if}
  {#if action && href}<a class="btn sm" {href}>{action}</a>{/if}
</div>

<style>
  .empty {
    display: flex;
    flex-direction: column;
    align-items: center;
    text-align: center;
    gap: 8px;
    padding: 32px 16px;
  }
  .ic {
    display: grid;
    place-items: center;
    width: 40px;
    height: 40px;
    border-radius: 50%;
    border: 1px solid var(--line-strong);
    color: var(--text-2);
  }
  h3 {
    font-size: 14px;
  }
  p {
    max-width: 44ch;
    font-size: 13px;
  }
  a.btn {
    margin-top: 4px;
    color: var(--text);
    text-decoration: none;
  }
</style>

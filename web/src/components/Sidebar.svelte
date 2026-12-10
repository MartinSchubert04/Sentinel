<script lang="ts">
  // Sidebar colapsable: ícono + etiqueta; colapsada quedan los íconos en el mismo lugar.
  // El botón de achicar es solo un ícono: a la derecha de Settings, o debajo si está
  // achicada. El ítem activo lleva fondo, ícono en acento y aria-current; expandida, además
  // una línea de acento en el borde izquierdo.
  import { PanelLeftClose, PanelLeftOpen, Search } from "@lucide/svelte";
  import Logo from "./Logo.svelte";
  import { app, has, toggleSidebar } from "../lib/app.svelte";
  import { NAV, SETTINGS, type NavItem } from "../lib/nav";
  import { href, route } from "../lib/router.svelte";

  const items = $derived(NAV.filter((n) => !n.module || has(n.module)));
  // En pantallas angostas la barra queda siempre achicada (y sin botón para expandirla).
  const mq = window.matchMedia("(max-width: 760px)");
  let narrow = $state(mq.matches);
  $effect(() => {
    const on = () => (narrow = mq.matches);
    mq.addEventListener("change", on);
    return () => mq.removeEventListener("change", on);
  });
  const collapsed = $derived(app.sidebarCollapsed || narrow);

  function active(n: NavItem): boolean {
    const p = route.parts;
    if (n.path.length === 0) return p.length === 0;
    if (n.id === "energia") return p[0] === "energia" && p[1] !== "facturas";
    return n.path.every((s, i) => p[i] === s);
  }
</script>

<nav class="sidebar" class:collapsed aria-label="Secciones">
  <a class="brand" href={href()} title={collapsed ? "Sentinel" : undefined}>
    <span class="logo"><Logo size={26} /></span>
    <span class="name">Sentinel</span>
  </a>

  <button class="item search" onclick={() => (app.paletteOpen = true)} title={collapsed ? "Buscar (Ctrl+K)" : undefined}>
    <span class="ic"><Search size={16} /></span>
    <span class="lbl">Buscar</span>
    <kbd>Ctrl K</kbd>
  </button>

  <ul>
    {#each items as n (n.id)}
      <li>
        <a
          class="item"
          class:child={!!n.parent}
          href={href(...n.path)}
          aria-current={active(n) ? "page" : undefined}
          title={collapsed ? n.label : undefined}
        >
          <span class="ic"><n.icon size={n.parent ? 15 : 16} strokeWidth={1.8} /></span>
          <span class="lbl">{n.label}</span>
        </a>
      </li>
    {/each}
  </ul>

  <div class="bottom">
    <a class="item" href={href(...SETTINGS.path)} aria-current={route.parts[0] === "settings" ? "page" : undefined} title={collapsed ? SETTINGS.label : undefined}>
      <span class="ic"><SETTINGS.icon size={16} strokeWidth={1.8} /></span>
      <span class="lbl">{SETTINGS.label}</span>
    </a>
    {#if !narrow}
      <button class="icon-btn toggle" onclick={toggleSidebar} title={collapsed ? "Expandir barra" : "Achicar barra"} aria-label={collapsed ? "Expandir barra" : "Achicar barra"} aria-expanded={!collapsed}>
        {#if collapsed}<PanelLeftOpen size={16} strokeWidth={1.8} />{:else}<PanelLeftClose size={16} strokeWidth={1.8} />{/if}
      </button>
    {/if}
  </div>
</nav>

<style>
  .sidebar {
    display: flex;
    flex-direction: column;
    width: var(--sidebar-w);
    flex: none;
    padding: 10px 8px;
    gap: 2px;
    background: var(--sidebar);
    border-right: 1px solid var(--line);
    overflow: hidden auto;
    transition: width 0.16s ease;
  }
  .sidebar.collapsed {
    width: var(--sidebar-w-collapsed);
  }
  ul {
    list-style: none;
    margin: 6px 0 0;
    padding: 0;
    display: flex;
    flex-direction: column;
    gap: 1px;
  }
  .brand {
    display: flex;
    align-items: center;
    gap: 9px;
    height: 36px;
    padding: 0 4px 0 5px;
    margin-bottom: 8px;
    color: var(--accent);
    text-decoration: none;
  }
  .brand .name {
    color: var(--text);
    font-weight: 650;
    font-size: 14.5px;
    letter-spacing: 0.01em;
  }
  .logo {
    display: grid;
    flex: none;
  }
  .item {
    position: relative;
    display: flex;
    align-items: center;
    gap: 10px;
    width: 100%;
    height: 32px;
    padding: 0 8px 0 10px;
    border-radius: var(--radius-sm);
    color: var(--text-2);
    text-decoration: none;
    font-size: 13px;
    font-weight: 520;
    white-space: nowrap;
    transition:
      background 0.12s,
      color 0.12s;
  }
  .item:hover {
    background: var(--hover);
    color: var(--text);
    text-decoration: none;
  }
  /* Elegido: como en Ethereon, fondo de campo y una línea de acento pegada al borde. */
  .item[aria-current="page"] {
    background: var(--sel);
    color: var(--text);
    box-shadow: inset 2px 0 0 var(--accent);
  }
  .item.child {
    padding-left: 22px;
    height: 28px;
    font-size: 12.5px;
  }
  .collapsed .item.child {
    padding-left: 10px;
  }
  .ic {
    display: grid;
    place-items: center;
    width: 16px;
    flex: none;
  }
  .item[aria-current="page"] .ic {
    color: var(--accent);
  }
  .lbl {
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .collapsed .lbl,
  .collapsed .name,
  .collapsed kbd {
    display: none;
  }
  .search {
    border: 1px solid var(--line);
    background: var(--surface-3);
    margin-bottom: 4px;
  }
  .collapsed .search {
    border-color: transparent;
    background: none;
  }
  kbd {
    margin-left: auto;
    font-family: var(--mono);
    font-size: 10.5px;
    color: var(--text-2);
    padding: 1px 5px;
    border: 1px solid var(--line-strong);
    border-radius: 4px;
  }
  .bottom {
    margin-top: auto;
    padding-top: 8px;
    border-top: 1px solid var(--line);
    display: flex;
    align-items: center;
    gap: 4px;
  }
  .bottom .item {
    flex: 1;
    min-width: 0;
  }
  .toggle {
    flex: none;
    width: 32px;
    height: 32px;
    color: var(--text-3);
  }
  .collapsed .bottom {
    flex-direction: column;
    align-items: stretch;
  }
  .collapsed .toggle {
    width: 100%;
  }
  /* Achicada: el elegido es un cuadrado con fondo, sin la línea pegada al ícono. */
  .collapsed .item[aria-current="page"] {
    box-shadow: none;
  }
</style>

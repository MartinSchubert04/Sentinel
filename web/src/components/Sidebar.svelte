<script lang="ts">
  // Sidebar colapsable: ícono + etiqueta; colapsada quedan los íconos en el mismo lugar.
  // El botón de colapsar no se mueve entre estados. El ítem activo lleva una barra de
  // acento con aire a los dos lados y aria-current.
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
    <button class="item" onclick={toggleSidebar} title={collapsed ? "Expandir la barra" : "Achicar la barra"} aria-expanded={!collapsed}>
      <span class="ic">{#if collapsed}<PanelLeftOpen size={16} strokeWidth={1.8} />{:else}<PanelLeftClose size={16} strokeWidth={1.8} />{/if}</span>
      <span class="lbl">Achicar</span>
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
    background: var(--surface-1);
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
    height: 30px;
    padding: 0 8px 0 10px;
    border-radius: var(--radius-sm);
    color: var(--text-2);
    text-decoration: none;
    font-size: 13px;
    font-weight: 500;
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
  .item[aria-current="page"] {
    background: var(--sel);
    color: var(--text);
  }
  /* Indicador: barra de acento dentro del ítem, con aire a los costados. */
  .item[aria-current="page"]::before {
    content: "";
    position: absolute;
    left: 3px;
    top: 7px;
    bottom: 7px;
    width: 2px;
    border-radius: 2px;
    background: var(--accent);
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
    border: 1px solid var(--line-strong);
    background: var(--surface-2);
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
    border-radius: 3px;
  }
  .bottom {
    margin-top: auto;
    padding-top: 8px;
    border-top: 1px solid var(--line);
    display: flex;
    flex-direction: column;
    gap: 1px;
  }
</style>

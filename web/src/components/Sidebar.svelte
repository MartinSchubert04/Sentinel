<script lang="ts">
  // Sidebar como el árbol de archivos de Neovim (NvimTree, el NetTree de Ethereon): renglones
  // compactos en mono, hijos colgados con una guía, cuentas chicas a la derecha
  // (lib/navcounts.svelte.ts) y el activo como en Ethereon: fondo de CursorLine, línea de
  // acento pegada al borde izquierdo, ícono en acento y aria-current. Achicada quedan los
  // íconos en el mismo lugar. El botón de achicar es solo un ícono, al lado de Settings.
  import { PanelLeftClose, PanelLeftOpen, Search } from "@lucide/svelte";
  import Logo from "./Logo.svelte";
  import { app, has, toggleSidebar } from "../lib/app.svelte";
  import { get } from "../lib/api";
  import { NAV, SETTINGS, type NavItem } from "../lib/nav";
  import { navCounts, setNavCount } from "../lib/navcounts.svelte";
  import { appHasProblem } from "../lib/status";
  import { href, route } from "../lib/router.svelte";
  import type { App, HostSummary } from "../lib/types";
  import { tr } from "../lib/i18n";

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

  /** El último hijo de un padre lleva └ en vez de ├. */
  function lastChild(i: number): boolean {
    const n = items[i];
    return !!n.parent && items[i + 1]?.parent !== n.parent;
  }

  // Cuentas de Hosts y Apps: un pedido liviano al abrir y cada minuto.
  async function counts() {
    if (has("hosts"))
      get<HostSummary[]>("/api/hosts")
        .then((h) => {
          const on = h.filter((x) => x.online).length;
          setNavCount("hosts", { text: `${on}/${h.length}`, tone: on < h.length ? "crit" : undefined, title: tr("{0} de {1} online", on, h.length) });
        })
        .catch(() => {});
    if (has("apps"))
      get<App[]>("/api/apps")
        .then((a) => {
          const shown = a.filter((x) => !x.hidden);
          const bad = shown.filter((x) => appHasProblem(x.state)).length;
          setNavCount(
            "apps",
            bad ? { text: `${bad}!`, tone: "warn", title: tr("{0} con problemas de {1}", bad, shown.length) } : { text: String(shown.length), title: `${shown.length} running` },
          );
        })
        .catch(() => {});
  }
  $effect(() => {
    if (!app.info) return;
    counts();
    const t = setInterval(counts, 60_000);
    return () => clearInterval(t);
  });
</script>

<nav class="sidebar" class:collapsed aria-label={tr("Secciones")}>
  <a class="brand" href={href()} title={collapsed ? "Sentinel" : undefined}>
    <span class="logo"><Logo size={20} /></span>
    <span class="name">sentinel</span>
    <span class="host ellipsis">{app.info?.hostname ?? ""}</span>
  </a>

  <button class="item search" onclick={() => (app.paletteOpen = true)} title={collapsed ? tr("Buscar (Ctrl+K)") : undefined}>
    <span class="ic"><Search size={14} /></span>
    <span class="lbl">{tr("Buscar…")}</span>
    <kbd>Ctrl K</kbd>
  </button>

  <div class="tree-label">{tr("Secciones")}</div>
  <ul>
    {#each items as n, i (n.id)}
      {@const c = navCounts[n.id]}
      <li>
        <a
          class="item"
          class:child={!!n.parent}
          class:last={lastChild(i)}
          href={href(...n.path)}
          aria-current={active(n) ? "page" : undefined}
          title={collapsed ? n.label : undefined}
        >
          {#if n.parent}<span class="guide" aria-hidden="true"></span>{/if}
          <span class="ic"><n.icon size={14} strokeWidth={1.8} /></span>
          <span class="lbl">{n.label}</span>
          {#if c}<span class="count {c.tone ?? ''}" title={c.title}>{c.text}</span>{/if}
        </a>
      </li>
    {/each}
  </ul>

  <div class="bottom">
    <a class="item" href={href(...SETTINGS.path)} aria-current={route.parts[0] === "settings" ? "page" : undefined} title={collapsed ? SETTINGS.label : undefined}>
      <span class="ic"><SETTINGS.icon size={14} strokeWidth={1.8} /></span>
      <span class="lbl">{SETTINGS.label}</span>
    </a>
    {#if !narrow}
      <button class="icon-btn toggle" onclick={toggleSidebar} title={collapsed ? tr("Expandir barra") : tr("Achicar barra")} aria-label={collapsed ? tr("Expandir barra") : tr("Achicar barra")} aria-expanded={!collapsed}>
        {#if collapsed}<PanelLeftOpen size={14} strokeWidth={1.8} />{:else}<PanelLeftClose size={14} strokeWidth={1.8} />{/if}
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
    padding: 0 0 6px;
    background: var(--sidebar);
    border-right: 1px solid var(--line);
    overflow: hidden auto;
    transition: width 0.16s ease;
    font-size: 12.5px;
  }
  .sidebar.collapsed {
    width: var(--sidebar-w-collapsed);
  }
  ul {
    list-style: none;
    margin: 0;
    padding: 0;
    display: flex;
    flex-direction: column;
  }
  /* Arriba, como la raíz del árbol: marca, nombre y el host del server. */
  .brand {
    display: flex;
    align-items: center;
    gap: 8px;
    height: 36px;
    padding: 0 10px 0 12px;
    border-bottom: 1px solid var(--line);
    color: var(--text);
    text-decoration: none;
    flex: none;
  }
  .brand:hover {
    text-decoration: none;
    background: var(--hover);
  }
  .brand .name {
    font-weight: 700;
    letter-spacing: 0.02em;
  }
  .brand .host {
    margin-left: auto;
    min-width: 0;
    font-size: 11px;
    color: var(--text-3);
  }
  .logo {
    display: grid;
    flex: none;
  }
  .tree-label {
    padding: 10px 12px 4px;
    font-size: 10.5px;
    font-weight: 600;
    letter-spacing: 0.08em;
    text-transform: uppercase;
    color: var(--text-3);
  }
  .item {
    position: relative;
    display: flex;
    align-items: center;
    gap: 8px;
    width: 100%;
    height: 26px;
    padding: 0 10px 0 12px;
    color: var(--text-2);
    text-align: left;
    text-decoration: none;
    white-space: nowrap;
    transition:
      background 0.1s,
      color 0.1s;
  }
  .item:hover {
    background: var(--hover);
    color: var(--text);
    text-decoration: none;
  }
  /* Activo: como en Ethereon, fondo (aquí la CursorLine) y una línea de acento en el borde. */
  .item[aria-current="page"] {
    background: var(--sel);
    color: var(--text);
    font-weight: 600;
    box-shadow: inset 2px 0 0 var(--accent);
  }
  .item[aria-current="page"] .ic {
    color: var(--accent);
  }
  /* Hijo: colgado con una guía de árbol (├ o └) en el color de las líneas. */
  .item.child {
    padding-left: 30px;
  }
  .guide {
    position: absolute;
    left: 19px;
    top: 0;
    bottom: 0;
    width: 8px;
    border-left: 1px solid var(--line-strong);
  }
  .guide::after {
    content: "";
    position: absolute;
    left: 0;
    top: 50%;
    width: 7px;
    border-top: 1px solid var(--line-strong);
  }
  .item.last .guide {
    bottom: 50%;
  }
  .ic {
    display: grid;
    place-items: center;
    width: 14px;
    flex: none;
  }
  .lbl {
    flex: 1;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .count {
    flex: none;
    font-size: 11px;
    font-weight: 500;
    color: var(--text-3);
    font-variant-numeric: tabular-nums;
  }
  .count.warn {
    color: var(--warn);
  }
  .count.crit {
    color: var(--crit);
  }
  .count.ok {
    color: var(--ok);
  }
  .search {
    width: auto;
    margin: 8px 8px 0;
    height: 28px;
    padding: 0 6px 0 8px;
    border: 1px solid var(--line);
    border-radius: var(--radius-sm);
    background: var(--surface-3);
    color: var(--text-3);
  }
  .search:hover {
    border-color: var(--line-strong);
  }
  .search kbd {
    margin-left: auto;
  }
  .bottom {
    margin-top: auto;
    padding-top: 4px;
    border-top: 1px solid var(--line);
    display: flex;
    align-items: center;
  }
  .bottom .item {
    flex: 1;
    min-width: 0;
  }
  .toggle {
    flex: none;
    margin-right: 6px;
    color: var(--text-3);
  }

  /* Achicada: solo íconos, en el mismo lugar. */
  .collapsed .lbl,
  .collapsed .name,
  .collapsed .host,
  .collapsed kbd,
  .collapsed .count,
  .collapsed .tree-label,
  .collapsed .guide {
    display: none;
  }
  .collapsed .brand {
    padding: 0;
    justify-content: center;
  }
  .collapsed .item,
  .collapsed .item.child {
    padding: 0;
    justify-content: center;
  }
  .collapsed .search {
    margin: 8px 0 6px;
    width: 100%;
    border-color: transparent;
    background: none;
    border-radius: 0;
  }
  .collapsed .bottom {
    flex-direction: column;
    align-items: stretch;
  }
  .collapsed .toggle {
    width: 100%;
    margin: 0;
    border-radius: 0;
  }
</style>

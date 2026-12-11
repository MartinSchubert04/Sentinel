<script lang="ts">
  import { tr } from "./lib/i18n";
  import { onMount, untrack, type Component } from "svelte";
  import Sidebar from "./components/Sidebar.svelte";
  import Statusline from "./components/Statusline.svelte";
  import CommandPalette from "./components/CommandPalette.svelte";
  import Confirm from "./components/Confirm.svelte";
  import Toasts from "./components/Toasts.svelte";
  import Banner from "./components/Banner.svelte";
  import Logo from "./components/Logo.svelte";
  import Overview from "./views/Overview.svelte";
  import Hosts from "./views/Hosts.svelte";
  import Apps from "./views/Apps.svelte";
  import Later from "./views/Later.svelte";
  import NotFound from "./views/NotFound.svelte";
  import { app, checkVersion, has, loadInfo } from "./lib/app.svelte";
  import { stream } from "./lib/stream.svelte";
  import { route } from "./lib/router.svelte";
  import { startPower } from "./lib/live.svelte";
  import { startAlerts } from "./lib/alerts.svelte";
  import { startSecurity } from "./lib/security.svelte";
  import { installTooltips } from "./lib/tooltip";
  import { confirmState } from "./lib/confirm.svelte";
  import { NAV } from "./lib/nav";
  import { scrollMemory } from "./lib/scroll";

  onMount(() => {
    installTooltips();
    loadInfo();
  });

  // Cada vez que el stream vuelve después de un corte, ¿cambió la versión del server?
  $effect(() => {
    if (stream.restored) untrack(checkVersion);
  });

  $effect(() => {
    if (has("power")) startPower();
    if (has("alerts")) startAlerts();
    if (has("security")) startSecurity();
  });

  // Las vistas pesadas (gráficos, tablas largas) se cargan aparte, la primera vez que se abren:
  // así el bundle principal no pasa los 300 kB y el Resumen aparece antes.
  const lazy: Record<string, () => Promise<{ default: Component<any> }>> = {
    energia: () => import("./views/Energy.svelte"),
    facturas: () => import("./views/Bills.svelte"),
    host: () => import("./views/HostDetail.svelte"),
    logs: () => import("./views/Logs.svelte"),
    hogar: () => import("./views/Home.svelte"),
    red: () => import("./views/Net.svelte"),
    alertas: () => import("./views/Alerts.svelte"),
    seguridad: () => import("./views/Security.svelte"),
    settings: () => import("./views/Settings.svelte"),
  };
  let loaded = $state<Record<string, Component<any>>>({});
  let lazyError = $state("");
  $effect(() => {
    const v = view.v;
    if (lazy[v] && !loaded[v])
      lazy[v]().then(
        (m) => (loaded[v] = m.default),
        (e) => (lazyError = String(e)),
      );
  });
  function onKey(e: KeyboardEvent) {
    if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === "k") {
      e.preventDefault();
      app.paletteOpen = !app.paletteOpen;
    }
  }

  const view = $derived.by(() => {
    const [a, b] = route.parts;
    if (!a) return { v: "resumen" };
    if (a === "energia") return { v: b === "facturas" ? "facturas" : "energia" };
    if (a === "hosts") return b ? { v: "host", id: b } : { v: "hosts" };
    if (a === "apps") return { v: "apps" };
    if (a === "hogar" && has("home")) return { v: "hogar" };
    if (a === "logs" && has("logs")) return { v: "logs" };
    if (a === "red" && has("net")) return { v: "red", tab: b, id: route.parts[2] };
    if (a === "alertas" && has("alerts")) return { v: "alertas", tab: b };
    if (a === "seguridad" && has("security")) return { v: "seguridad", tab: b };
    if (a === "settings") return { v: "settings", tab: b };
    const later = NAV.find((n) => n.path[0] === a && ["hogar", "red", "logs", "alertas"].includes(n.id));
    if (later) return { v: "later", label: later.label };
    return { v: "404" };
  });

  const Lazy = $derived(loaded[view.v]);

  // Título de la pestaña del navegador según la vista.
  $effect(() => {
    const names: Record<string, string> = { resumen: tr("Resumen"), energia: tr("Energía"), facturas: tr("Facturas"), hosts: "Hosts", host: "Host", apps: "Apps", logs: "Logs", hogar: tr("Hogar"), red: tr("Red"), alertas: tr("Alertas"), seguridad: tr("Seguridad"), settings: "Settings" };
    document.title = `${names[view.v] ?? "Sentinel"} · Sentinel`;
  });
</script>

<svelte:window onkeydown={onKey} />

{#if !app.info}
  <div class="boot">
    <span class="mark"><Logo size={40} /></span>
    {#if app.error}
      <div class="boot-err">
        <Banner text={tr("No se pudo hablar con el server: {0}", app.error)} retry={loadInfo} />
      </div>
    {:else}
      <p class="muted">{tr("Conectando con el server…")}</p>
    {/if}
  </div>
{:else}
  <div class="shell">
    <Sidebar />
    <main class="content" use:scrollMemory>
      {#key view.v + (view.v === "red" ? "" : (view.id ?? ""))}
        <div class="page">
          {#if view.v === "resumen"}<Overview />
          {:else if view.v === "hosts"}<Hosts />
          {:else if view.v === "apps"}<Apps />
          {:else if lazy[view.v]}
            {#if Lazy}<Lazy id={view.id} tab={view.tab} />{:else if lazyError}<Banner text={tr("No se pudo cargar esta sección: {0}", lazyError)} />{/if}
          {:else if view.v === "later"}<Later label={view.label!} />
          {:else}<NotFound />
          {/if}
        </div>
      {/key}
    </main>
  </div>
  <Statusline />
{/if}

{#if app.paletteOpen}<CommandPalette />{/if}
{#if confirmState.open}<Confirm />{/if}
<Toasts />

<style>
  :global(#app) {
    display: flex;
    flex-direction: column;
  }
  .shell {
    flex: 1;
    min-height: 0;
    display: flex;
  }
  .content {
    flex: 1;
    min-width: 0;
    overflow: auto;
    scrollbar-gutter: stable;
  }
  .page {
    max-width: 1480px;
    margin: 0 auto;
    padding: 14px 16px 24px;
    animation: rise 0.16s ease-out;
  }
  @media (max-width: 760px) {
    .page {
      padding: 10px 10px 20px;
    }
  }
  @keyframes rise {
    from {
      opacity: 0;
      transform: translateY(4px);
    }
  }
  .boot {
    flex: 1;
    display: flex;
    flex-direction: column;
    align-items: center;
    justify-content: center;
    gap: 14px;
  }
  .mark {
    color: var(--accent);
  }
  .boot-err {
    width: min(520px, calc(100vw - 32px));
  }
</style>

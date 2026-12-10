<script lang="ts">
  // Búsqueda con Ctrl+K: salta a secciones, equipos, apps y pestañas de Settings.
  import { Search, Server, LayoutGrid, Settings, ExternalLink, CornerDownLeft, Palette } from "@lucide/svelte";
  import { onMount, tick as svelteTick } from "svelte";
  import { app, has } from "../lib/app.svelte";
  import { get } from "../lib/api";
  import { NAV, SETTINGS_TABS } from "../lib/nav";
  import { THEMES, theme, setTheme } from "../lib/theme.svelte";
  import { go } from "../lib/router.svelte";
  import { fadeQuick, pop } from "../lib/motion";
  import type { App, HostSummary } from "../lib/types";
  import type { Component } from "svelte";

  interface Item {
    key: string;
    group: string;
    label: string;
    hint?: string;
    icon: Component<{ size?: number }>;
    run: () => void;
    external?: boolean;
    /** Palabras extra para encontrarlo (no se muestran). */
    keys?: string;
  }

  // Sinónimos de cada página, para encontrarla aunque no se escriba el nombre exacto.
  const KEYS: Record<string, string> = {
    resumen: "inicio home tablero",
    energia: "consumo potencia enchufes kwh watts luz",
    facturas: "luz tarifa precio factura proyeccion subsidio",
    equipos: "hosts pc server hub cpu ram temperatura",
    apps: "servicios docker contenedores links",
  };

  let q = $state("");
  let active = $state(0);
  let input: HTMLInputElement;
  let listEl = $state<HTMLDivElement>();
  let hosts = $state<HostSummary[]>([]);
  let apps = $state<App[]>([]);
  const opener = document.activeElement as HTMLElement | null;

  onMount(() => {
    input.focus();
    if (has("hosts")) get<HostSummary[]>("/api/hosts").then((h) => (hosts = h)).catch(() => {});
    if (has("apps")) get<App[]>("/api/apps").then((a) => (apps = a.filter((x) => !x.hidden))).catch(() => {});
    return () => opener?.focus?.();
  });

  const all = $derived<Item[]>([
    ...NAV.filter((n) => !n.module || has(n.module)).map((n) => ({
      key: "nav-" + n.id,
      group: "Secciones",
      label: n.label,
      icon: n.icon,
      keys: KEYS[n.id],
      run: () => go(...n.path),
    })),
    {
      key: "nav-settings",
      group: "Secciones",
      label: "Settings",
      icon: Settings,
      keys: "configuracion ajustes opciones",
      run: () => go("settings"),
    },
    ...hosts.map((h) => ({
      key: "host-" + h.id,
      group: "Equipos",
      label: h.name,
      hint: h.online ? "En línea" : "Sin respuesta",
      icon: Server,
      run: () => go("equipos", h.id),
    })),
    ...apps.map((a) => ({
      key: "app-" + a.id,
      group: "Apps",
      label: a.name,
      hint: a.url ? a.desc : "Solo accesible desde el server",
      icon: a.url ? ExternalLink : LayoutGrid,
      external: !!a.url,
      run: () => (a.url ? window.open(a.url, "_blank", "noopener") : go("apps")),
    })),
    ...SETTINGS_TABS.filter((t) => !t.module || has(t.module)).map((t) => ({
      key: "set-" + t.id,
      group: "Settings",
      label: `Settings: ${t.label}`,
      icon: Settings,
      run: () => go("settings", t.id),
    })),
    ...THEMES.map((t) => ({
      key: "theme-" + t.id,
      group: "Tema",
      label: `Tema: ${t.name}`,
      hint: t.id === theme.id ? "El actual" : t.desc,
      icon: Palette,
      run: () => setTheme(t.id),
    })),
  ]);

  const norm = (s: string) => s.normalize("NFD").replace(/[̀-ͯ]/g, "").toLowerCase();
  const shown = $derived.by(() => {
    const n = norm(q.trim());
    if (!n) return all;
    const words = n.split(/\s+/);
    return all
      .map((it) => {
        const hay = norm(`${it.label} ${it.hint ?? ""} ${it.group} ${it.keys ?? ""}`);
        if (!words.every((w) => hay.includes(w))) return null;
        return { it, score: norm(it.label).startsWith(words[0]) ? 0 : 1 };
      })
      .filter((x): x is { it: Item; score: number } => !!x)
      .sort((a, b) => a.score - b.score)
      .map((x) => x.it);
  });

  function close() {
    app.paletteOpen = false;
  }

  function run(it: Item | undefined) {
    if (!it) return;
    close();
    it.run();
  }

  async function onKey(e: KeyboardEvent) {
    if (e.key === "Escape") {
      e.preventDefault();
      close();
    } else if (e.key === "ArrowDown" || e.key === "ArrowUp") {
      e.preventDefault();
      const d = e.key === "ArrowDown" ? 1 : -1;
      active = (active + d + shown.length) % Math.max(1, shown.length);
      await svelteTick();
      listEl?.querySelector(`[data-i="${active}"]`)?.scrollIntoView({ block: "nearest" });
    } else if (e.key === "Enter") {
      e.preventDefault();
      run(shown[active]);
    }
  }
</script>

<div class="scrim" role="presentation" onclick={close} transition:fadeQuick></div>
<div class="palette" role="dialog" aria-modal="true" aria-label="Buscar" transition:pop>
  <div class="bar">
    <Search size={16} />
    <input
      bind:this={input}
      bind:value={q}
      oninput={() => (active = 0)}
      onkeydown={onKey}
      placeholder="Ir a una sección, un equipo o una app…"
      role="combobox"
      aria-expanded="true"
      aria-controls="palette-list"
      aria-activedescendant={shown[active] ? `pi-${shown[active].key}` : undefined}
    />
    <kbd>Esc</kbd>
  </div>
  <div class="list" id="palette-list" role="listbox" bind:this={listEl}>
    {#each shown as it, i (it.key)}
      {#if i === 0 || shown[i - 1].group !== it.group}
        <div class="group" role="presentation">{it.group}</div>
      {/if}
      <div
        id="pi-{it.key}"
        class="opt"
        class:active={i === active}
        role="option"
        tabindex="-1"
        aria-selected={i === active}
        data-i={i}
        onpointermove={() => (active = i)}
        onclick={() => run(it)}
        onkeydown={() => {}}
      >
        <span class="ic"><it.icon size={15} /></span>
        <span class="label ellipsis">{it.label}</span>
        {#if it.hint}<span class="hint ellipsis">{it.hint}</span>{/if}
        {#if i === active}<span class="enter"><CornerDownLeft size={13} />{it.external ? "Abrir" : "Ir"}</span>{/if}
      </div>
    {:else}
      <div class="none">No hay nada que se llame "{q}".</div>
    {/each}
  </div>
</div>

<style>
  .scrim {
    position: fixed;
    inset: 0;
    z-index: 80;
    background: rgba(5, 6, 9, 0.55);
  }
  .palette {
    position: fixed;
    z-index: 81;
    top: 12vh;
    left: 50%;
    width: min(560px, calc(100vw - 24px));
    translate: -50% 0;
    background: var(--surface-2);
    border: 1px solid var(--line-strong);
    border-radius: var(--radius);
    box-shadow: var(--pop-shadow);
    overflow: hidden;
    display: flex;
    flex-direction: column;
    max-height: 70vh;
  }
  .bar {
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 0 12px;
    color: var(--text-2);
    border-bottom: 1px solid var(--line);
  }
  .bar input,
  .bar input:focus-visible {
    height: 46px;
    border: 0;
    background: none;
    box-shadow: none;
    outline: none;
    padding: 0;
    font-size: 14px;
  }
  kbd {
    font-family: var(--mono);
    font-size: 10.5px;
    padding: 1px 5px;
    border: 1px solid var(--line-strong);
    border-radius: 3px;
  }
  .list {
    overflow: auto;
    padding: 4px 6px 8px;
  }
  .group {
    padding: 8px 8px 4px;
    font-size: 11px;
    font-weight: 600;
    letter-spacing: 0.06em;
    text-transform: uppercase;
    color: var(--text-2);
  }
  .opt {
    display: flex;
    align-items: center;
    gap: 10px;
    height: 34px;
    padding: 0 8px;
    border-radius: var(--radius-sm);
    cursor: pointer;
  }
  .opt.active {
    background: var(--sel);
  }
  .ic {
    display: grid;
    color: var(--text-2);
  }
  .opt.active .ic {
    color: var(--accent);
  }
  .label {
    flex: none;
    max-width: 60%;
  }
  .hint {
    flex: 1;
    color: var(--text-2);
    font-size: 12px;
  }
  .enter {
    display: flex;
    align-items: center;
    gap: 4px;
    margin-left: auto;
    font-size: 11.5px;
    color: var(--text-2);
  }
  .none {
    padding: 16px;
    color: var(--text-2);
  }
</style>

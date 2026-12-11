<script lang="ts">
  // Búsqueda con Ctrl+K: salta a secciones, hosts, apps y pestañas de Settings. Se ve como
  // Telescope (o el QuickOpen de Ethereon): una ventana para escribir con "> " y la cuenta,
  // otra con los resultados, cada una con su título sobre el borde.
  import { Server, LayoutGrid, Settings, ExternalLink, CornerDownLeft, Palette, Shield, ShieldCheck, RefreshCw } from "@lucide/svelte";
  import { onMount, tick as svelteTick } from "svelte";
  import { app, has } from "../lib/app.svelte";
  import { get } from "../lib/api";
  import { NAV, SETTINGS_TABS } from "../lib/nav";
  import { THEMES, theme, setTheme } from "../lib/theme.svelte";
  import { scanSecurity, security } from "../lib/security.svelte";
  import { go } from "../lib/router.svelte";
  import { fadeQuick, pop } from "../lib/motion";
  import type { App, HostSummary } from "../lib/types";
  import type { Component } from "svelte";
  import { tr } from "../lib/i18n";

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
    resumen: tr("inicio home tablero"),
    energia: tr("consumo potencia enchufes kwh watts luz"),
    facturas: tr("luz tarifa precio factura proyeccion subsidio"),
    hosts: tr("equipos pc server hub cpu ram temperatura temp"),
    apps: tr("servicios docker contenedores containers links"),
    seguridad: tr("security hallazgos findings vulnerabilidades cve puertos ssh firewall score"),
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
      group: tr("Secciones"),
      label: n.label,
      icon: n.icon,
      keys: KEYS[n.id],
      run: () => go(...n.path),
    })),
    {
      key: "nav-settings",
      group: tr("Secciones"),
      label: "Settings",
      icon: Settings,
      keys: tr("configuracion ajustes opciones"),
      run: () => go("settings"),
    },
    ...(has("security")
      ? [
          { key: "sec-checks", group: tr("Secciones"), label: tr("Seguridad: Checks"), icon: ShieldCheck, keys: tr("security chequeos lo que se miro"), run: () => go("seguridad", "checks") },
          {
            key: "sec-scan",
            group: tr("Secciones"),
            label: tr("Seguridad: Escanear ahora"),
            hint: security.data?.running ? tr("Ya está escaneando") : tr("Corre todos los checks"),
            icon: security.data?.running ? Shield : RefreshCw,
            keys: "security scan escanear",
            run: () => {
              if (!security.data?.running) scanSecurity();
              go("seguridad");
            },
          },
        ]
      : []),
    ...hosts.map((h) => ({
      key: "host-" + h.id,
      group: "Hosts",
      label: h.name,
      hint: h.online ? "Online" : "Offline",
      icon: Server,
      run: () => go("hosts", h.id),
    })),
    ...apps.map((a) => ({
      key: "app-" + a.id,
      group: "Apps",
      label: a.name,
      hint: a.url ? a.desc : tr("Solo accesible desde el server"),
      icon: a.url ? ExternalLink : LayoutGrid,
      external: !!a.url,
      run: () => (a.url ? window.open(a.url, "_blank", "noopener") : go("apps")),
    })),
    ...SETTINGS_TABS.filter((t) => !t.module || has(t.module)).map((t) => ({
      key: "set-" + t.id,
      group: "Settings",
      label: `Settings: ${t.label}`,
      keys: t.id === "hosts" ? "equipos" : t.id,
      icon: Settings,
      run: () => go("settings", t.id),
    })),
    ...THEMES.map((t) => ({
      key: "theme-" + t.id,
      group: "Theme",
      label: `Theme: ${t.name}`,
      keys: tr("tema apariencia colores"),
      hint: t.id === theme.id ? tr("El actual") : t.desc,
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
<div class="palette" role="dialog" aria-modal="true" aria-label={tr("Buscar")} transition:pop>
  <div class="win prompt">
    <span class="title">{tr("Buscar")}</span>
    <span class="caret" aria-hidden="true">&gt;</span>
    <input
      bind:this={input}
      bind:value={q}
      oninput={() => (active = 0)}
      onkeydown={onKey}
      placeholder={tr("sección, host o app…")}
      role="combobox"
      aria-expanded="true"
      aria-controls="palette-list"
      aria-activedescendant={shown[active] ? `pi-${shown[active].key}` : undefined}
    />
    <span class="count">{shown.length}/{all.length}</span>
  </div>
  <div class="win results">
    <span class="title">{tr("Resultados")}</span>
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
          <span class="ic"><it.icon size={14} /></span>
          <span class="label ellipsis">{it.label}</span>
          {#if it.hint}<span class="hint ellipsis">{it.hint}</span>{/if}
          {#if i === active}<span class="enter"><CornerDownLeft size={12} />{it.external ? tr("abrir") : tr("ir")}</span>{/if}
        </div>
      {:else}
        <div class="none"><span class="tilde" aria-hidden="true">~</span>{tr("No hay nada que se llame \"{0}\".", q)}</div>
      {/each}
    </div>
    <div class="keys" aria-hidden="true">
      <span><kbd>↑</kbd><kbd>↓</kbd> {tr("moverse")}</span><span><kbd>Enter</kbd> {tr("ir")}</span><span><kbd>Esc</kbd> {tr("cerrar")}</span>
    </div>
  </div>
</div>

<style>
  .scrim {
    position: fixed;
    inset: 0;
    z-index: 80;
    background: rgba(0, 0, 0, 0.5);
  }
  .palette {
    position: fixed;
    z-index: 81;
    top: 12vh;
    left: 50%;
    width: min(600px, calc(100vw - 24px));
    translate: -50% 0;
    display: flex;
    flex-direction: column;
    gap: 10px;
    max-height: 72vh;
    font-family: var(--mono);
  }
  /* Ventana con el título sobre el borde, como las de Telescope. */
  .win {
    position: relative;
    background: var(--surface-2);
    border: 1px solid var(--line-strong);
    border-radius: var(--radius);
    box-shadow: var(--pop-shadow);
  }
  .title {
    position: absolute;
    top: -8px;
    left: 10px;
    padding: 0 5px;
    font-size: 11px;
    line-height: 14px;
    font-weight: 600;
    color: var(--text-2);
    background: var(--surface-2);
  }
  .prompt {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 0 12px;
    border-color: var(--accent-line);
  }
  .prompt .title {
    color: var(--accent);
  }
  .caret {
    color: var(--accent);
    font-weight: 700;
  }
  .prompt input,
  .prompt input:focus-visible {
    height: 40px;
    border: 0;
    background: none;
    box-shadow: none;
    outline: none;
    padding: 0;
    font-size: 13px;
  }
  .count {
    flex: none;
    font-size: 11px;
    color: var(--text-3);
    font-variant-numeric: tabular-nums;
  }
  .results {
    min-height: 0;
    display: flex;
    flex-direction: column;
  }
  .list {
    overflow: auto;
    padding: 8px 0 6px;
  }
  .group {
    padding: 6px 12px 2px;
    font-size: 10.5px;
    font-weight: 600;
    letter-spacing: 0.08em;
    text-transform: uppercase;
    color: var(--text-3);
  }
  .opt {
    display: flex;
    align-items: center;
    gap: 9px;
    height: 26px;
    padding: 0 12px;
    cursor: pointer;
    font-size: 12.5px;
  }
  .opt.active {
    background: var(--sel);
    box-shadow: inset 2px 0 0 var(--accent);
  }
  .ic {
    display: grid;
    color: var(--text-3);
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
    color: var(--text-3);
    font-size: 11.5px;
  }
  .enter {
    display: flex;
    align-items: center;
    gap: 4px;
    margin-left: auto;
    font-size: 11px;
    color: var(--text-2);
  }
  .none {
    padding: 8px 12px;
    color: var(--text-2);
  }
  .tilde {
    color: var(--text-3);
    margin-right: 10px;
  }
  .keys {
    display: flex;
    justify-content: flex-end;
    gap: 14px;
    padding: 5px 12px;
    border-top: 1px solid var(--line);
    font-size: 11px;
    color: var(--text-3);
  }
  .keys span {
    display: inline-flex;
    align-items: center;
    gap: 3px;
  }
  .keys kbd:last-of-type {
    margin-right: 3px;
  }
</style>

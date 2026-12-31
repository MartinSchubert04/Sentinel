<script lang="ts">
  // Logs de todos los equipos: búsqueda con sintaxis (ver la ayuda), facetas a la izquierda,
  // histograma por nivel arriba (arrastrar elige un rango) y la lista, con la más nueva abajo.
  // "Live" se suscribe a logs.tail.<búsqueda>; si se sube en la lista, se pausa solo y
  // junta lo que llega hasta que se vuelve abajo.
  import { onDestroy, untrack } from "svelte";
  import { Search, CircleHelp, Radio, Pause, X, ScrollText, CircleAlert, ArrowDown, TriangleAlert } from "@lucide/svelte";
  import PageHeader from "../components/PageHeader.svelte";
  import Seg from "../components/Seg.svelte";
  import Banner from "../components/Banner.svelte";
  import Empty from "../components/Empty.svelte";
  import LogHistogram from "../components/LogHistogram.svelte";
  import LogList from "../components/LogList.svelte";
  import { get, errText, ApiError } from "../lib/api";
  import { subscribe } from "../lib/stream.svelte";
  import { href } from "../lib/router.svelte";
  import { num, hourMin, day } from "../lib/format";
  import { LEVEL_COLOR, hashQuery, hasFilter, toggleFilter, dropKey, tailTopic } from "../lib/logs";
  import type { LogFacet, LogFacets, LogHistogram as Hist, LogLevel, LogLine, LogSearch, LogTailEvent } from "../lib/types";
  import { tr } from "../lib/i18n";

  type Preset = "15m" | "1h" | "6h" | "24h" | "7d" | "30d";
  const PRESETS: { value: Preset; label: string; ms: number }[] = [
    { value: "15m", label: "15 min", ms: 15 * 60_000 },
    { value: "1h", label: "1 h", ms: 3600_000 },
    { value: "6h", label: "6 h", ms: 6 * 3600_000 },
    { value: "24h", label: "24 h", ms: 86400_000 },
    { value: "7d", label: "7 d", ms: 7 * 86400_000 },
    { value: "30d", label: "30 d", ms: 30 * 86400_000 },
  ];
  const PAGE = 300;
  const MAX_LINES = 20_000;

  let draft = $state(hashQuery());
  let q = $state(hashQuery());
  let preset = $state<Preset>("24h");
  /** Rango elegido en el histograma (ms); null = el preset hasta ahora. */
  let custom = $state<{ from: number; to: number } | null>(null);

  let lines = $state<LogLine[]>([]);
  let more = $state(false);
  let total = $state<{ n: number; approx: boolean } | null>(null);
  let hist = $state<Hist | null>(null);
  let facets = $state<LogFacets | null>(null);
  let loading = $state(true);
  let loadingMore = $state(false);
  let error = $state("");
  let syntax = $state("");
  let took = $state(0);

  let live = $state(false);
  let atBottom = $state(true);
  let pending = $state<LogLine[]>([]);
  const paused = $derived(live && !atBottom);

  let list: LogList | undefined = $state();
  let helpOpen = $state(false);
  let showAllUnits = $state(false);

  const range = () => {
    if (custom) return custom;
    const to = Date.now();
    return { from: to - PRESETS.find((p) => p.value === preset)!.ms, to };
  };
  const qs = (extra: Record<string, string | number> = {}) => {
    const r = range();
    const p = new URLSearchParams({ q, from: String(r.from), to: String(r.to), tz: String(-new Date().getTimezoneOffset()) });
    for (const [k, v] of Object.entries(extra)) p.set(k, String(v));
    return p.toString();
  };

  let seq = 0;
  async function load() {
    const my = ++seq;
    loading = lines.length === 0;
    error = "";
    const query = qs();
    const [s, h, f] = await Promise.allSettled([
      get<LogSearch>(`/api/logs/search?${query}&limit=${PAGE}`),
      get<Hist>(`/api/logs/histogram?${query}`),
      get<LogFacets>(`/api/logs/facets?${query}`),
    ]);
    if (my !== seq) return;
    loading = false;
    const bad = [s, h, f].find((x) => x.status === "rejected") as PromiseRejectedResult | undefined;
    if (bad) {
      const e = bad.reason;
      if (e instanceof ApiError && e.status === 400) syntax = e.message;
      else error = errText(e);
      return;
    }
    syntax = "";
    const sr = (s as PromiseFulfilledResult<LogSearch>).value;
    lines = [...sr.lines].reverse();
    more = sr.next != null;
    total = { n: sr.total, approx: !!sr.approx };
    took = sr.took_ms;
    hist = (h as PromiseFulfilledResult<Hist>).value;
    facets = (f as PromiseFulfilledResult<LogFacets>).value;
    pending = [];
    list?.toBottom();
  }

  /** Solo histograma y facetas (en vivo, cada 30 s). */
  async function refreshSide() {
    const my = seq;
    const query = qs();
    try {
      const [h, f] = await Promise.all([get<Hist>(`/api/logs/histogram?${query}`), get<LogFacets>(`/api/logs/facets?${query}`)]);
      if (my !== seq) return;
      hist = h;
      facets = f;
      total = { n: f.total, approx: !!f.approx };
    } catch {
      /* el próximo refresco lo intenta de nuevo */
    }
  }

  async function loadMore() {
    if (!lines.length || loadingMore) return;
    loadingMore = true;
    const my = seq;
    try {
      const s = await get<LogSearch>(`/api/logs/search?${qs({ before: lines[0].id, limit: PAGE })}`);
      if (my !== seq) return;
      lines = [...[...s.lines].reverse(), ...lines];
      more = s.next != null;
    } catch (e) {
      error = errText(e);
    } finally {
      loadingMore = false;
    }
  }

  // Recargar cuando cambia la búsqueda o el rango.
  $effect(() => {
    void q;
    void preset;
    void custom;
    untrack(load);
  });

  function apply(next: string) {
    next = next.trim().replace(/\s+/g, " ");
    draft = next;
    if (next === q) {
      load();
      return;
    }
    q = next;
    const base = href("logs");
    history.replaceState(history.state, "", next ? `${base}?q=${encodeURIComponent(next)}` : base);
  }

  function onfilter(key: string, value: string) {
    apply(toggleFilter(q, key, value));
  }

  function choosePreset(p: Preset) {
    custom = null;
    preset = p;
    // since: dentro de la búsqueda achicaría el rango elegido: se saca.
    if (/(^|\s)since:/i.test(q)) apply(dropKey(q, "since"));
  }

  function select(from: number, to: number) {
    live = false;
    custom = { from, to };
  }

  // ---------- en vivo ----------
  $effect(() => {
    if (!live) return;
    const topic = tailTopic(q);
    const seen = new Set<number>();
    untrack(() => lines.forEach((l) => seen.add(l.id)));
    const off = subscribe<LogTailEvent>(topic, (ev) => {
      const fresh = ev.lines.filter((l) => !seen.has(l.id));
      fresh.forEach((l) => seen.add(l.id));
      if (ev.repeats?.length) {
        const byId = new Map(ev.repeats.map((r) => [r.id, r]));
        lines = lines.map((l) => (byId.has(l.id) ? { ...l, repeat: byId.get(l.id)!.repeat, last_ts: byId.get(l.id)!.last_ts } : l));
      }
      if (!fresh.length) return;
      if (paused) {
        pending = [...pending, ...fresh].slice(-5000);
        return;
      }
      add(fresh);
    });
    const side = setInterval(() => !document.hidden && refreshSide(), 30_000);
    return () => {
      off();
      clearInterval(side);
    };
  });

  function add(fresh: LogLine[]) {
    const next = lines.concat(fresh);
    lines = next.length > MAX_LINES ? next.slice(next.length - MAX_LINES) : next;
    if (next.length > MAX_LINES) more = true;
  }

  // Al volver abajo, entra lo que se juntó durante la pausa.
  $effect(() => {
    if (live && atBottom && pending.length) {
      const p = pending;
      untrack(() => {
        pending = [];
        add(p);
      });
    }
  });

  function toggleLive() {
    live = !live;
    if (live) {
      if (custom) custom = null; // en vivo siempre es "hasta ahora"
      else load();
      atBottom = true;
    }
  }

  function follow() {
    atBottom = true;
    list?.toBottom();
  }

  onDestroy(() => (seq = -1));

  // ---------- presentación ----------
  const showDate = $derived.by(() => {
    const r = custom ?? { from: Date.now() - PRESETS.find((p) => p.value === preset)!.ms, to: Date.now() };
    return r.to - r.from > 20 * 3600_000;
  });
  const customText = $derived(custom ? `${day(custom.from)} ${hourMin(custom.from)} – ${custom.to - custom.from > 86400_000 ? day(custom.to) + " " : ""}${hourMin(custom.to)}` : "");

  const FACETS: { key: "host" | "source" | "unit" | "level"; title: string; field: keyof LogFacets }[] = [
    { key: "level", title: "Level", field: "levels" },
    { key: "host", title: "Host", field: "hosts" },
    { key: "source", title: "Source", field: "sources" },
    { key: "unit", title: tr("Unit o container"), field: "units" },
  ];
  const SOURCE_LABEL: Record<string, string> = { journald: "journald", docker: "Docker", sentinel: "Sentinel", device: tr("Placas") };
  const dropped = $derived(facets ? Object.entries(facets.dropped.rate).filter(([, n]) => n > 0) : []);

  const EXAMPLES: { q: string; text: string }[] = [
    { q: "timeout", text: tr("líneas con esa palabra (en el mensaje o la unit)") },
    { q: "conex*", text: tr("palabras que empiezan así") },
    { q: '"no space left"', text: tr("la frase exacta") },
    { q: "error -retry", text: tr("con error y sin retry") },
    { q: "host:hub", text: tr("de un host (host:hub|server para dos)") },
    { q: "source:docker", text: tr("source: docker, journald o sentinel") },
    { q: "unit:frigate", text: tr("unit o container; unit:ssh también encuentra ssh.service") },
    { q: "unit:cron*", text: tr("con comodín; -unit:cron* para excluir") },
    { q: "level:error", text: tr("level exacto: debug, info, notice, warn, error, crit") },
    { q: "level:>=warn", text: tr("warn y peores (también >, <=, <)") },
    { q: "since:1h", text: tr("solo lo último: s, m, h, d o w (since:7d)") },
  ];

  function onHelpKey(e: KeyboardEvent) {
    if (e.key === "Escape" && helpOpen) {
      helpOpen = false;
      (document.getElementById("logs-help-btn") as HTMLElement | null)?.focus();
    }
  }
  function clickOutside(node: HTMLElement) {
    const h = (e: PointerEvent) => {
      if (helpOpen && !node.contains(e.target as Node)) helpOpen = false;
    };
    document.addEventListener("pointerdown", h, true);
    return { destroy: () => document.removeEventListener("pointerdown", h, true) };
  }
</script>

<svelte:window onkeydown={onHelpKey} />

<PageHeader title="Logs" sub={tr("Lo que escriben los hosts, sus servicios y containers, y Sentinel.")}>
  <Seg label={tr("Rango")} value={custom ? ("" as Preset) : preset} options={PRESETS.map((p) => ({ value: p.value, label: p.label, title: tr("Últimos {0}", p.label) }))} onchange={choosePreset} />
  <button class="btn live" class:on={live} aria-pressed={live} onclick={toggleLive} title={tr("Tail: mostrar las líneas nuevas a medida que llegan")}>
    {#if live && paused}<Pause size={14} />{:else}<Radio size={14} />{/if}
    {live ? (paused ? "Paused" : "Live") : "Live"}
  </button>
</PageHeader>

<form class="searchbar" onsubmit={(e) => (e.preventDefault(), apply(draft))} use:clickOutside>
  <label class="field-wrap" class:bad={!!syntax}>
    <Search size={15} />
    <input
      class="mono"
      bind:value={draft}
      placeholder={tr("Buscar: error host:hub level:>=warn \"frase exacta\"")}
      spellcheck="false"
      autocomplete="off"
      aria-label={tr("Búsqueda")}
      aria-invalid={!!syntax}
      aria-describedby={syntax ? "logs-syntax" : undefined}
    />
    {#if draft}
      <button type="button" class="icon-btn clear" title={tr("Borrar la búsqueda")} onclick={() => apply("")}><X size={14} /></button>
    {/if}
  </label>
  <button class="btn primary" type="submit">{tr("Buscar")}</button>
  <button type="button" id="logs-help-btn" class="icon-btn help" title={tr("Cómo buscar")} aria-expanded={helpOpen} aria-controls="logs-help" onclick={() => (helpOpen = !helpOpen)}>
    <CircleHelp size={16} />
  </button>
  {#if helpOpen}
    <div class="helppop" id="logs-help" role="dialog" aria-label={tr("Cómo buscar")}>
      <p class="muted small">{tr("Todo se combina: tienen que cumplirse todas las condiciones. Un - adelante excluye. Hacé clic en un ejemplo para sumarlo a la búsqueda.")}</p>
      <ul>
        {#each EXAMPLES as ex (ex.q)}
          <li>
            <button type="button" class="ex mono" onclick={() => (apply(`${draft} ${ex.q}`), (helpOpen = false))}>{ex.q}</button>
            <span class="muted">{ex.text}</span>
          </li>
        {/each}
      </ul>
    </div>
  {/if}
</form>
{#if syntax}
  <p class="syntax" id="logs-syntax" role="alert"><CircleAlert size={14} />{syntax}</p>
{/if}

{#if error}
  <div class="mb"><Banner text={tr("No se pudieron cargar los logs: {0}", error)} retry={load} /></div>
{/if}

<section class="panel histo">
  <div class="panel-head">
    <h2>{tr("Volumen por nivel")}</h2>
    {#if custom}
      <span class="chip sel">{customText}<button class="chip-x" title={tr("Volver a los últimos {0}", PRESETS.find((p) => p.value === preset)?.label)} onclick={() => (custom = null)}><X size={12} /></button></span>
    {/if}
    <span class="grow"></span>
    {#if total}
      <span class="sub num">{total.approx ? "≈ " : ""}{num(total.n)} {total.n === 1 ? tr("línea") : tr("líneas")}{took ? ` · ${took} ms` : ""}</span>
    {/if}
  </div>
  <div class="panel-body">
    {#if hist}
      <LogHistogram data={hist} onselect={select} />
    {:else if syntax}
      <p class="muted small">{tr("Corregí la búsqueda para ver el volumen.")}</p>
    {:else}
      <span class="skeleton" style="height: 130px"></span>
    {/if}
  </div>
</section>

<div class="body">
  <aside class="facets" aria-label={tr("Filtros")}>
    {#if facets}
      {#each FACETS as f (f.key)}
        {@const items = facets[f.field] as LogFacet[]}
        {@const shown = f.key === "unit" && !showAllUnits ? items.slice(0, 12) : items}
        <section class="facet">
          <h3 class="section-label">{f.title}</h3>
          {#if !items.length}
            <p class="muted small">{tr("Nada en este rango.")}</p>
          {/if}
          <ul>
            {#each shown as it (it.value)}
              {@const on = hasFilter(q, f.key, it.value)}
              <li>
                <button class="fitem" class:on aria-pressed={on} onclick={() => onfilter(f.key, it.value)} title={on ? tr("Sacar {0}:{1} de la búsqueda", f.key, it.value) : tr("Agregar {0}:{1} a la búsqueda", f.key, it.value)}>
                  <span class="box" aria-hidden="true"></span>
                  {#if f.key === "level"}<span class="dot" style="background: var({LEVEL_COLOR[it.value as LogLevel]})"></span>{/if}
                  <span class="v ellipsis mono">{f.key === "source" ? (SOURCE_LABEL[it.value] ?? it.value) : it.value || tr("(sin unit)")}</span>
                  <span class="n num">{num(it.n)}</span>
                </button>
              </li>
            {/each}
          </ul>
          {#if f.key === "unit" && items.length > 12}
            <button class="btn ghost sm" onclick={() => (showAllUnits = !showAllUnits)}>{showAllUnits ? tr("Ver menos") : tr("Ver todas ({0})", items.length)}</button>
          {/if}
        </section>
      {/each}
      {#if facets.approx}
        <p class="muted small note">{tr("Con texto, las cantidades salen de las últimas 50.000 líneas que coinciden.")}</p>
      {/if}
      {#if dropped.length || facets.dropped.queue}
        <p class="dropped small" title={tr("Desde que arrancó el server. El tope se cambia en Settings → Logs.")}>
          <TriangleAlert size={13} />
          <span>
            {tr("Descartadas por el tope de líneas por segundo: {0}{1}.", dropped.map(([h, n]) => `${h} ${num(n)}`).join(", ") || tr("ninguna"), facets.dropped.queue ? tr("; por escritura atrasada: {0}", num(facets.dropped.queue)) : "")}
            <a href={href("settings", "logs")}>Settings → Logs</a>
          </span>
        </p>
      {/if}
    {:else if !syntax}
      {#each [0, 1, 2] as i (i)}<span class="skeleton" style="height: 90px; margin-bottom: 14px"></span>{/each}
    {/if}
  </aside>

  <section class="panel results">
    {#if loading}
      <div class="pad">{#each [0, 1, 2, 3, 4, 5] as i (i)}<span class="skeleton" style="height: 18px; margin: 8px 0"></span>{/each}</div>
    {:else if !lines.length}
      {#if syntax}
        <Empty icon={CircleAlert} title={tr("La búsqueda tiene un error")} text={tr("Corregila arriba; el botón ? tiene ejemplos de la sintaxis.")} />
      {:else if q || custom}
        <Empty icon={ScrollText} title={tr("Ninguna línea coincide")} text={tr("Probá con un rango más largo, sacá algún filtro o revisá la búsqueda (el botón ? tiene ejemplos).")} />
      {:else}
        <Empty
          icon={ScrollText}
          title={tr("Todavía no hay logs en este rango")}
          text={tr("Los hosts mandan sus logs (journald y Docker) si está activo \"Pedir logs a los agentes\". Los mensajes de Sentinel entran siempre.")}
          action={tr("Ir a Settings → Hosts")}
          href={href("settings", "hosts")}
        />
      {/if}
    {:else}
      <LogList bind:this={list} {lines} bind:atBottom {showDate} {onfilter} head={more ? moreHead : undefined} />
      {#if paused}
        <div class="paused" role="status">
          <Pause size={14} />
          <span>{tr("Pausado mientras mirás más arriba{0}", pending.length ? ` · ${num(pending.length)} ${pending.length === 1 ? tr("línea nueva") : tr("líneas nuevas")}` : "")}</span>
          <button class="btn sm primary" onclick={follow}><ArrowDown size={14} />Follow</button>
        </div>
      {/if}
    {/if}
  </section>
</div>

{#snippet moreHead()}
  <button class="btn sm" onclick={loadMore} disabled={loadingMore}>{loadingMore ? tr("Cargando…") : tr("Cargar más")}</button>
{/snippet}

<style>
  .searchbar {
    position: relative;
    display: flex;
    gap: 8px;
    align-items: center;
    margin-bottom: 6px;
  }
  .field-wrap {
    flex: 1;
    display: flex;
    align-items: center;
    gap: 8px;
    height: 34px;
    padding: 0 6px 0 10px;
    background: var(--surface-3);
    border: 1px solid var(--line-strong);
    border-radius: var(--radius-sm);
    color: var(--text-2);
  }
  .field-wrap:focus-within {
    border-color: var(--accent);
    outline: 1px solid var(--accent);
  }
  .field-wrap.bad {
    border-color: var(--crit);
  }
  .field-wrap input {
    flex: 1;
    min-width: 0;
    height: 100%;
    background: none;
    border: 0;
    outline: none;
    color: var(--text);
    font-size: 13px;
  }
  .helppop {
    position: absolute;
    top: calc(100% + 6px);
    right: 0;
    z-index: 20;
    width: min(560px, calc(100vw - 32px));
    padding: 12px 14px;
    background: var(--surface-2);
    border: 1px solid var(--line-strong);
    border-radius: var(--radius);
    animation: grow 0.12s ease-out;
    transform-origin: top right;
  }
  @keyframes grow {
    from {
      opacity: 0;
      transform: scale(0.97);
    }
  }
  .helppop ul {
    list-style: none;
    margin: 8px 0 0;
    padding: 0;
    display: grid;
    grid-template-columns: max-content 1fr;
    gap: 4px 12px;
    align-items: baseline;
  }
  .helppop li {
    display: contents;
  }
  .helppop .muted {
    font-size: 12.5px;
  }
  .ex {
    justify-self: start;
    padding: 1px 6px;
    background: var(--surface-3);
    border: 1px solid var(--line-strong);
    border-radius: var(--radius-sm);
    color: var(--text);
    font-size: 12px;
    cursor: pointer;
  }
  .ex:hover {
    border-color: var(--accent);
  }
  .syntax {
    display: flex;
    align-items: flex-start;
    gap: 6px;
    margin: 4px 0 10px;
    color: var(--crit);
    font-size: 12.5px;
  }
  .syntax :global(svg) {
    flex: none;
    margin-top: 2px;
  }
  .mb {
    margin: 8px 0 12px;
  }
  .live.on {
    border-color: var(--accent);
    color: var(--accent);
  }
  .histo {
    margin: 10px 0 14px;
  }
  .histo .panel-body {
    padding: 10px 14px 8px;
  }
  .chip.sel {
    color: var(--text);
    padding-right: 2px;
  }
  .chip-x {
    display: inline-grid;
    place-items: center;
    width: 16px;
    height: 16px;
    border-radius: 50%;
    background: none;
    border: 0;
    color: var(--text-2);
    cursor: pointer;
  }
  .chip-x:hover {
    color: var(--text);
    background: var(--hover);
  }
  .body {
    display: grid;
    grid-template-columns: 264px minmax(0, 1fr);
    gap: 14px;
    align-items: start;
  }
  .facet {
    margin-bottom: 16px;
  }
  .facet h3 {
    margin: 0 0 6px;
  }
  .facet ul {
    list-style: none;
    margin: 0;
    padding: 0;
  }
  .fitem {
    display: flex;
    align-items: center;
    gap: 7px;
    width: 100%;
    height: 26px;
    padding: 0 6px;
    background: none;
    border: 0;
    border-radius: var(--radius-sm);
    color: var(--text);
    font-size: 12.5px;
    text-align: left;
    cursor: pointer;
  }
  .fitem:hover {
    background: var(--hover);
  }
  .fitem:focus-visible {
    outline: 2px solid var(--accent);
    outline-offset: -2px;
  }
  .fitem .box {
    width: 12px;
    height: 12px;
    flex: none;
    border: 1px solid var(--control);
    border-radius: 3px;
  }
  .fitem.on {
    background: var(--sel);
  }
  .fitem.on .box {
    background: var(--accent);
    border-color: var(--accent);
    box-shadow: inset 0 0 0 2px var(--sel);
  }
  .fitem .dot {
    width: 8px;
    height: 8px;
    border-radius: 50%;
    flex: none;
  }
  .fitem .v {
    flex: 1;
    min-width: 0;
  }
  .fitem .n {
    color: var(--text-2);
    font-family: var(--mono);
    font-size: 11.5px;
  }
  .note {
    margin: 0 0 10px;
  }
  .dropped {
    display: flex;
    gap: 6px;
    align-items: flex-start;
    color: var(--text-2);
  }
  .dropped :global(svg) {
    flex: none;
    margin-top: 2px;
    color: var(--warn);
  }
  .results {
    position: relative;
    height: max(380px, calc(100vh - 360px));
    overflow: hidden;
  }
  .pad {
    padding: 8px 14px;
  }
  .paused {
    position: absolute;
    left: 50%;
    bottom: 12px;
    transform: translateX(-50%);
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 6px 6px 6px 12px;
    background: var(--surface-2);
    border: 1px solid var(--line-strong);
    border-radius: var(--radius);
    font-size: 12.5px;
    color: var(--text-2);
    white-space: nowrap;
  }
  @media (max-width: 1000px) {
    .body {
      grid-template-columns: 1fr;
    }
    .facets {
      display: grid;
      grid-template-columns: repeat(auto-fill, minmax(200px, 1fr));
      gap: 0 14px;
    }
  }
</style>

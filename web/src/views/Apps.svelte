<script lang="ts">
  // Apps: una tarjeta por app viva del server. La tarjeta entera abre el link en otra
  // pestaña; las que no tienen link se ven igual, sin acción, con la razón en el tooltip.
  // El lápiz abre el cajón para cambiar nombre, descripción, ícono, link u ocultarla.
  // La lista visible llega en vivo por apps.list; las ocultas salen de ?all=1. Cada tarjeta
  // muestra CPU, RAM y uptime, en vivo por apps.stats.
  import { Search, PencilLine, LayoutGrid, ExternalLink, EyeOff, CircleAlert, Cpu, MemoryStick, Clock } from "@lucide/svelte";
  import PageHeader from "../components/PageHeader.svelte";
  import Banner from "../components/Banner.svelte";
  import Empty from "../components/Empty.svelte";
  import StateBadge from "../components/StateBadge.svelte";
  import Seg from "../components/Seg.svelte";
  import Drawer from "../components/Drawer.svelte";
  import Switch from "../components/Switch.svelte";
  import { ApiError, get, put, errText } from "../lib/api";
  import { resource } from "../lib/resource.svelte";
  import { subscribe } from "../lib/stream.svelte";
  import { toast } from "../lib/toast.svelte";
  import { href } from "../lib/router.svelte";
  import { has } from "../lib/app.svelte";
  import { logsHref } from "../lib/logs";
  import { appHasProblem, appStatus } from "../lib/status";
  import { bytesText, duration, pctText } from "../lib/format";
  import type { App, AppOverride, AppStats } from "../lib/types";
  import { tr } from "../lib/i18n";

  const apps = resource(() => get<App[]>("/api/apps"), { every: 60_000 });
  const all = resource(() => get<App[]>("/api/apps?all=1"), { every: 120_000 });
  $effect(() => subscribe<App[]>("apps.list", (d) => apps.set(d)));
  // CPU, RAM y uptime en vivo: apps.list no se vuelve a mandar cuando solo cambia el consumo.
  // Suscribirse hace que el server mida (solo mientras esta vista está abierta).
  let stats = $state<Record<string, AppStats>>({});
  $effect(() => subscribe<AppStats[]>("apps.stats", (d) => (stats = Object.fromEntries(d.map((s) => [s.id, s])))));
  const hiddenApps = $derived((all.data ?? []).filter((a) => a.hidden));

  let q = $state("");
  let filter = $state<"all" | "bad" | "hidden">("all");
  let editing = $state<App | null>(null);
  let form = $state<Required<AppOverride>>({ name: "", desc: "", icon: "", url: "", hidden: false });
  let errors = $state<Record<string, string>>({});
  let saving = $state(false);
  let saveError = $state("");
  let broken = $state<Record<string, boolean>>({});

  const KIND: Record<string, string> = { docker: "Docker", service: tr("Servicio"), process: tr("Proceso") };

  const list = $derived.by(() => {
    const n = q.trim().toLowerCase();
    return (filter === "hidden" ? hiddenApps : (apps.data ?? []).filter((a) => !a.hidden))
      .filter((a) => filter !== "bad" || appHasProblem(a.state))
      .filter((a) => !n || `${a.name} ${a.desc} ${a.container ?? ""} ${a.image ?? ""}`.toLowerCase().includes(n))
      .sort((a, b) => Number(appHasProblem(b.state)) - Number(appHasProblem(a.state)) || a.name.localeCompare(b.name, "es"));
  });
  const counts = $derived({
    bad: (apps.data ?? []).filter((a) => !a.hidden && appHasProblem(a.state)).length,
    hidden: hiddenApps.length,
  });

  /** Por qué la tarjeta no abre nada. */
  function noLink(a: App): string {
    if (!a.web) return tr("Es un servicio sin página web.");
    if (a.ports.length && a.ports.every((p) => p.scope === "local")) return tr("Solo accesible desde el server: escucha en 127.0.0.1.");
    return tr("Solo accesible desde el server: no hay un link por Tailscale. Se puede cargar uno a mano con el lápiz.");
  }
  // En la tarjeta, el primer puerto (el web si hay) y "+N": la lista entera va en el tooltip,
  // así todas las tarjetas quedan de un renglón.
  const portList = (a: App) => [...new Set([...a.ports].sort((x, y) => Number(y.web) - Number(x.web)).map((p) => p.port))];
  const ports = (a: App) => {
    const l = portList(a);
    return l.length > 1 ? `${l[0]} +${l.length - 1}` : `${l[0] ?? ""}`;
  };
  // Lo último medido: apps.stats si llegó, si no lo que vino con la lista. CPU es % del server
  // entero, así que casi siempre es chico: con un decimal hasta 10 %.
  const use = (a: App) => stats[a.id] ?? a;
  const cpuText = (v: number | null) => (v == null ? "—" : pctText(v, v < 10 ? 1 : 0));
  // Uptime con la unidad mayor nomás ("41 min", "5 h", "3 d"), para que entre en el renglón; el
  // tooltip trae el completo.
  const upShort = (s: number) => (s >= 86400 ? `${Math.floor(s / 86400)} d` : s >= 3600 ? `${Math.floor(s / 3600)} h` : `${Math.floor(s / 60)} min`);

  function edit(a: App) {
    editing = a;
    const o = a.override ?? {};
    form = { name: o.name ?? "", desc: o.desc ?? "", icon: o.icon ?? "", url: o.url ?? "", hidden: a.hidden };
    errors = {};
    saveError = "";
  }

  const words = $derived(form.desc.trim() ? form.desc.trim().split(/\s+/).length : 0);

  async function save() {
    if (!editing) return;
    if (words > 5) {
      errors = { desc: tr("Como mucho 5 palabras.") };
      return;
    }
    saving = true;
    errors = {};
    saveError = "";
    try {
      await put(`/api/apps/${encodeURIComponent(editing.id)}`, $state.snapshot(form));
      toast(tr("Cambios guardados"));
      broken[editing.id] = false;
      editing = null;
      apps.reload();
      all.reload();
    } catch (e) {
      if (e instanceof ApiError && e.errors) errors = e.errors;
      saveError = errText(e);
    } finally {
      saving = false;
    }
  }
</script>

<PageHeader title="Apps" sub={tr("Lo que corre en el server, con su link para abrirlo.")}>
  <label class="inbox search">
    <Search size={14} />
    <input placeholder={tr("Buscar")} bind:value={q} aria-label={tr("Buscar apps")} />
  </label>
  <Seg
    bind:value={filter}
    label={tr("Filtro")}
    options={[
      { value: "all", label: tr("Todas") },
      { value: "bad", label: counts.bad ? tr("Con problemas · {0}", counts.bad) : tr("Con problemas") },
      { value: "hidden", label: counts.hidden ? tr("Ocultas · {0}", counts.hidden) : tr("Ocultas") },
    ]}
  />
</PageHeader>

{#if apps.loading}
  <div class="grid">
    {#each Array(8) as _, i (i)}<div class="panel card"><span class="skeleton" style="height: 68px"></span></div>{/each}
  </div>
{:else if apps.error && !apps.data}
  <Banner text={tr("No se pudo cargar la lista de apps: {0}", apps.error)} retry={apps.reload} />
{:else if !apps.data?.length}
  <div class="panel">
    <Empty icon={LayoutGrid} title={tr("No se encontró ninguna app")} text={tr("Sentinel lista los containers de Docker, los servicios con puertos abiertos y lo publicado con tailscale serve. Revisá el socket de Docker en Settings.")} action={tr("Ir a Settings → Apps")} href={href("settings", "apps")} />
  </div>
{:else if !list.length}
  <div class="panel">
    <Empty title={tr("Nada para mostrar")} text={q ? tr("Ninguna app coincide con \"{0}\".", q) : filter === "bad" ? tr("Todas las apps andan.") : tr("No hay apps ocultas.")} />
  </div>
{:else}
  <div class="grid">
    {#each list as a (a.id)}
      {@const st = appStatus(a.state)}
      <div class="panel card" class:nolink={!a.url} class:bad={appHasProblem(a.state)}>
        {#if a.url}
          <a class="cover" href={a.url} target="_blank" rel="noopener noreferrer" aria-label={tr("Abrir {0} en otra pestaña", a.name)}></a>
        {:else}
          <span class="cover" title={noLink(a)}></span>
        {/if}
        <div class="logo">
          {#if a.icon && !broken[a.id]}
            <img src={a.icon} alt="" width="36" height="36" loading="lazy" onerror={() => (broken[a.id] = true)} />
          {:else}
            <span class="initial" aria-hidden="true">{a.name.slice(0, 1).toUpperCase()}</span>
          {/if}
        </div>
        <div class="info">
          <div class="title">
            <span class="name ellipsis">{a.name}</span>
            {#if a.url}<ExternalLink size={12} class="ext" />{/if}
          </div>
          <span class="desc" title={a.desc || undefined}>{a.desc || tr("Sin descripción")}</span>
          <div class="foot">
            <StateBadge tone={st.tone} label={st.label} />
            <span class="meta ellipsis" title={portList(a).length > 1 ? `Ports: ${portList(a).join(", ")}` : undefined}>{KIND[a.kind] ?? a.kind}{a.ports.length ? ` · ${ports(a)}` : ""}</span>
            {#if a.hidden}<span class="chip"><EyeOff size={11} /> {tr("Oculta")}</span>{/if}
          </div>
          {#if a.state !== "stopped"}
            {@const s = use(a)}
            <div class="stats num">
              <span title={tr("CPU: % del server entero (100 % = todos los cores al máximo)")}><Cpu size={12} />{cpuText(s.cpu)}</span>
              <span title={tr("RAM que usa ahora")}><MemoryStick size={12} />{s.ram == null ? "—" : bytesText(s.ram)}</span>
              {#if s.uptime > 0}<span title={tr("Uptime: arrancó hace {0}", duration(s.uptime))}><Clock size={12} />{upShort(s.uptime)}</span>{/if}
            </div>
          {/if}
        </div>
        <button class="icon-btn edit" title={tr("Editar {0}", a.name)} onclick={() => edit(a)}><PencilLine size={14} /></button>
      </div>
    {/each}
  </div>
{/if}

{#if editing}
  <Drawer title={tr("Editar {0}", editing.name)} onclose={() => (editing = null)}>
    {#if saveError}<Banner text={saveError} />{/if}
    <p class="muted small">{tr("Lo que cambies acá pisa lo que Sentinel detecta solo. Vacío = usar lo detectado (se ve de fondo en cada campo).")}</p>
    <label class="field">
      <span class="label">{tr("Nombre")}</span>
      <input bind:value={form.name} placeholder={editing.auto.name} aria-invalid={!!errors.name} />
      {#if errors.name}<span class="error"><CircleAlert size={13} />{errors.name}</span>{/if}
    </label>
    <label class="field">
      <span class="label">{tr("Descripción")}</span>
      <input bind:value={form.desc} placeholder={editing.auto.desc || tr("Sin descripción")} aria-invalid={!!errors.desc || words > 5} maxlength="60" />
      <span class="hint" class:over={words > 5}>{tr("Un renglón, hasta 5 palabras ({0} de 5).", words)}</span>
      {#if errors.desc}<span class="error"><CircleAlert size={13} />{errors.desc}</span>{/if}
    </label>
    <label class="field">
      <span class="label">{tr("Ícono")}</span>
      <input bind:value={form.icon} class="mono" placeholder={tr("home-assistant o https://…")} aria-invalid={!!errors.icon} />
      <span class="hint">{tr("Un nombre de dashboard-icons (por ejemplo home-assistant) o la URL de una imagen. Si no carga, se muestra la inicial.")}</span>
      {#if errors.icon}<span class="error"><CircleAlert size={13} />{errors.icon}</span>{/if}
    </label>
    <label class="field">
      <span class="label">Link</span>
      <input bind:value={form.url} class="mono" placeholder={editing.auto.url || "https://app.example.ts.net"} aria-invalid={!!errors.url} />
      <span class="hint">{tr("Lo que se abre al hacer clic en la tarjeta. Vacío: la tarjeta no abre nada.")}</span>
      {#if errors.url}<span class="error"><CircleAlert size={13} />{errors.url}</span>{/if}
    </label>
    <Switch bind:checked={form.hidden}>{tr("Ocultar en la grilla y en la búsqueda")}</Switch>
    <dl class="kv">
      <dt>{tr("Tipo")}</dt>
      <dd>{KIND[editing.kind] ?? editing.kind}</dd>
      {#if editing.container}<dt>Container</dt><dd class="mono">{editing.container}{#if has("logs")} · <a href={logsHref(`unit:${editing.container}`)}>{tr("Ver logs")}</a>{/if}</dd>{/if}
      {#if editing.image}<dt>{tr("Imagen")}</dt><dd class="mono ellipsis">{editing.image}</dd>{/if}
      {#if editing.project}<dt>Compose</dt><dd class="mono">{editing.project}</dd>{/if}
      {#if editing.unit}<dt>Unit</dt><dd class="mono">{editing.unit}{#if has("logs")} · <a href={logsHref(`unit:${editing.unit}`)}>{tr("Ver logs")}</a>{/if}</dd>{/if}
      <dt>Ports</dt>
      <dd class="mono">{editing.ports.map((p) => `${p.port}/${p.proto}${p.scope === "local" ? " (local)" : ""}`).join(", ") || "—"}</dd>
      {#if editing.title}<dt>{tr("Título de la página")}</dt><dd class="ellipsis">{editing.title}</dd>{/if}
    </dl>
    {#snippet footer()}
      <span style="flex: 1"></span>
      <button class="btn" onclick={() => (editing = null)}>{tr("Cancelar")}</button>
      <button class="btn primary" onclick={save} disabled={saving}>{saving ? tr("Guardando…") : tr("Guardar")}</button>
    {/snippet}
  </Drawer>
{/if}

<style>
  .search {
    width: 220px;
    height: 28px;
  }
  .grid {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(280px, 1fr));
    gap: 10px;
  }
  .card {
    position: relative;
    display: flex;
    gap: 12px;
    padding: 12px;
    transition: border-color 0.12s;
  }
  .card:not(.nolink):hover,
  .card:has(.cover:focus-visible) {
    border-color: var(--control);
  }
  .card:has(.cover:focus-visible) {
    outline: 2px solid color-mix(in srgb, var(--accent) 75%, transparent);
    outline-offset: 2px;
  }
  .card.bad {
    border-color: color-mix(in srgb, var(--crit) 30%, var(--line));
  }
  /* El link cubre toda la tarjeta; el lápiz queda por encima. */
  .cover {
    position: absolute;
    inset: 0;
    z-index: 1;
    border-radius: inherit;
  }
  .cover:focus-visible {
    outline: none;
  }
  .nolink .cover {
    cursor: default;
  }
  .logo {
    flex: none;
    width: 36px;
    height: 36px;
  }
  .logo img {
    width: 36px;
    height: 36px;
    border-radius: var(--radius);
    object-fit: contain;
    display: block;
  }
  .initial {
    display: grid;
    place-items: center;
    width: 36px;
    height: 36px;
    border-radius: var(--radius);
    background: var(--surface-3);
    border: 1px solid var(--line-strong);
    font-weight: 650;
    font-size: 15px;
    color: var(--text-2);
  }
  .info {
    display: flex;
    flex: 1;
    flex-direction: column;
    min-width: 0;
    gap: 1px;
  }
  /* Solo el renglón del nombre le deja lugar al lápiz; la descripción y el pie usan todo el
     ancho de la tarjeta. */
  .title {
    display: flex;
    align-items: center;
    gap: 5px;
    min-width: 0;
    padding-right: 24px;
  }
  .name {
    font-weight: 600;
  }
  .title :global(.ext) {
    flex: none;
    color: var(--text-3);
  }
  /* Hasta dos renglones: las descripciones son cortas (5 palabras) pero en tarjetas angostas no
     entran en uno. */
  .desc {
    font-size: 12.5px;
    line-height: 1.35;
    color: var(--text-2);
    display: -webkit-box;
    -webkit-box-orient: vertical;
    -webkit-line-clamp: 2;
    line-clamp: 2;
    overflow: hidden;
    overflow-wrap: anywhere;
  }
  .foot {
    display: flex;
    align-items: center;
    gap: 8px;
    margin-top: 6px;
    min-width: 0;
  }
  .foot .meta {
    min-width: 0;
  }
  /* CPU, RAM y uptime: un renglón chico, sin rótulos (el ícono y el tooltip dicen qué es). */
  .stats {
    display: flex;
    flex-wrap: wrap;
    gap: 2px 12px;
    margin-top: 5px;
    font-size: 11.5px;
    color: var(--text-2);
  }
  .stats span {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    white-space: nowrap;
  }
  .stats :global(svg) {
    flex: none;
    color: var(--text-3);
  }
  .foot :global(.badge),
  .foot .chip {
    flex: none;
  }
  .edit {
    position: absolute;
    top: 8px;
    right: 8px;
    z-index: 2;
    color: var(--text-3);
  }
  .card:hover .edit,
  .edit:focus-visible {
    color: var(--text-2);
  }
  .small {
    font-size: 12.5px;
  }
  .hint.over {
    color: var(--crit);
  }
  .kv {
    display: grid;
    grid-template-columns: max-content 1fr;
    gap: 6px 14px;
    margin: 6px 0 0;
    padding-top: 12px;
    border-top: 1px solid var(--line);
    font-size: 13px;
  }
  .kv dt {
    color: var(--text-2);
  }
  .kv dd {
    margin: 0;
    min-width: 0;
  }
</style>

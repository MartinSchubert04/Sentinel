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
  import { app, has } from "../lib/app.svelte";
  import { logsHref } from "../lib/logs";
  import { appHasProblem, appStatus } from "../lib/status";
  import { bytesText, duration, num, pctText } from "../lib/format";
  import type { App, AppOverride, AppStats } from "../lib/types";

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

  const KIND: Record<string, string> = { docker: "Docker", service: "Servicio", process: "Proceso" };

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
    if (!a.web) return "Es un servicio sin página web.";
    if (a.ports.length && a.ports.every((p) => p.scope === "local")) return "Solo accesible desde el server: escucha en 127.0.0.1.";
    return "Solo accesible desde el server: no hay un link por Tailscale. Se puede cargar uno a mano con el lápiz.";
  }
  // En la tarjeta, el primer puerto (el web si hay) y "+N": la lista entera va en el tooltip,
  // así todas las tarjetas quedan de un renglón.
  const portList = (a: App) => [...new Set([...a.ports].sort((x, y) => Number(y.web) - Number(x.web)).map((p) => p.port))];
  const ports = (a: App) => {
    const l = portList(a);
    return l.length > 1 ? `${l[0]} +${l.length - 1}` : `${l[0] ?? ""}`;
  };
  // Lo último medido: apps.stats si llegó, si no lo que vino con la lista. CPU es % del server
  // entero, así que casi siempre es chico: con un decimal hasta 10 %, y lo que da 0,0 % en
  // milicores (milésimas de un core: 1000 mCPU = un core entero), que sí distingue 2 de 40.
  const use = (a: App) => stats[a.id] ?? a;
  const mcpu = (v: number) => (v / 100) * (app.info?.cores ?? 0) * 1000;
  function cpuText(v: number | null): string {
    if (v == null) return "—";
    if (v >= 0.05 || !app.info?.cores) return pctText(v, v < 10 ? 1 : 0);
    const m = mcpu(v);
    return `${m === 0 ? "0" : m < 0.1 ? "<0,1" : num(m, m < 10 ? 1 : 0)} mCPU`;
  }
  function cpuTitle(v: number | null): string {
    const base = "CPU: % del server entero (100 % = todos los cores al máximo)";
    if (v == null || v >= 0.05 || !app.info?.cores) return base;
    return `${base}. Menos de 0,05 % se muestra en milicores: 1000 mCPU es un core entero (el server tiene ${app.info.cores}); ${v.toLocaleString("es-AR", { maximumSignificantDigits: 2 })} % del server.`;
  }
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
      errors = { desc: "Como mucho 5 palabras." };
      return;
    }
    saving = true;
    errors = {};
    saveError = "";
    try {
      await put(`/api/apps/${encodeURIComponent(editing.id)}`, $state.snapshot(form));
      toast("Cambios guardados");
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

<PageHeader title="Apps" sub="Lo que corre en el server, con su link para abrirlo.">
  <label class="inbox search">
    <Search size={14} />
    <input placeholder="Buscar" bind:value={q} aria-label="Buscar apps" />
  </label>
  <Seg
    bind:value={filter}
    label="Filtro"
    options={[
      { value: "all", label: "Todas" },
      { value: "bad", label: counts.bad ? `Con problemas · ${counts.bad}` : "Con problemas" },
      { value: "hidden", label: counts.hidden ? `Ocultas · ${counts.hidden}` : "Ocultas" },
    ]}
  />
</PageHeader>

{#if apps.loading}
  <div class="grid">
    {#each Array(8) as _, i (i)}<div class="panel card"><span class="skeleton" style="height: 68px"></span></div>{/each}
  </div>
{:else if apps.error && !apps.data}
  <Banner text="No se pudo cargar la lista de apps: {apps.error}" retry={apps.reload} />
{:else if !apps.data?.length}
  <div class="panel">
    <Empty icon={LayoutGrid} title="No se encontró ninguna app" text="Sentinel lista los containers de Docker, los servicios con puertos abiertos y lo publicado con tailscale serve. Revisá el socket de Docker en Settings." action="Ir a Settings → Apps" href={href("settings", "apps")} />
  </div>
{:else if !list.length}
  <div class="panel">
    <Empty title="Nada para mostrar" text={q ? `Ninguna app coincide con "${q}".` : filter === "bad" ? "Todas las apps andan." : "No hay apps ocultas."} />
  </div>
{:else}
  <div class="grid">
    {#each list as a (a.id)}
      {@const st = appStatus(a.state)}
      <div class="panel card" class:nolink={!a.url} class:bad={appHasProblem(a.state)}>
        {#if a.url}
          <a class="cover" href={a.url} target="_blank" rel="noopener noreferrer" aria-label="Abrir {a.name} en otra pestaña"></a>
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
          <span class="desc" title={a.desc || undefined}>{a.desc || "Sin descripción"}</span>
          <div class="foot">
            <StateBadge tone={st.tone} label={st.label} />
            <span class="meta ellipsis" title={portList(a).length > 1 ? `Ports: ${portList(a).join(", ")}` : undefined}>{KIND[a.kind] ?? a.kind}{a.ports.length ? ` · ${ports(a)}` : ""}</span>
            {#if a.hidden}<span class="chip"><EyeOff size={11} /> Oculta</span>{/if}
          </div>
          {#if a.state !== "stopped"}
            {@const s = use(a)}
            <div class="stats num">
              <span title={cpuTitle(s.cpu)}><Cpu size={12} />{cpuText(s.cpu)}</span>
              <span title="RAM que usa ahora"><MemoryStick size={12} />{s.ram == null ? "—" : bytesText(s.ram)}</span>
              {#if s.uptime > 0}<span title="Uptime: arrancó hace {duration(s.uptime)}"><Clock size={12} />{upShort(s.uptime)}</span>{/if}
            </div>
          {/if}
        </div>
        <button class="icon-btn edit" title="Editar {a.name}" onclick={() => edit(a)}><PencilLine size={14} /></button>
      </div>
    {/each}
  </div>
{/if}

{#if editing}
  <Drawer title="Editar {editing.name}" onclose={() => (editing = null)}>
    {#if saveError}<Banner text={saveError} />{/if}
    <p class="muted small">Lo que cambies acá pisa lo que Sentinel detecta solo. Vacío = usar lo detectado (se ve de fondo en cada campo).</p>
    <label class="field">
      <span class="label">Nombre</span>
      <input bind:value={form.name} placeholder={editing.auto.name} aria-invalid={!!errors.name} />
      {#if errors.name}<span class="error"><CircleAlert size={13} />{errors.name}</span>{/if}
    </label>
    <label class="field">
      <span class="label">Descripción</span>
      <input bind:value={form.desc} placeholder={editing.auto.desc || "Sin descripción"} aria-invalid={!!errors.desc || words > 5} maxlength="60" />
      <span class="hint" class:over={words > 5}>Un renglón, hasta 5 palabras ({words} de 5).</span>
      {#if errors.desc}<span class="error"><CircleAlert size={13} />{errors.desc}</span>{/if}
    </label>
    <label class="field">
      <span class="label">Ícono</span>
      <input bind:value={form.icon} class="mono" placeholder="home-assistant o https://…" aria-invalid={!!errors.icon} />
      <span class="hint">Un nombre de dashboard-icons (por ejemplo home-assistant) o la URL de una imagen. Si no carga, se muestra la inicial.</span>
      {#if errors.icon}<span class="error"><CircleAlert size={13} />{errors.icon}</span>{/if}
    </label>
    <label class="field">
      <span class="label">Link</span>
      <input bind:value={form.url} class="mono" placeholder={editing.auto.url || "https://app.example.ts.net"} aria-invalid={!!errors.url} />
      <span class="hint">Lo que se abre al hacer clic en la tarjeta. Vacío: la tarjeta no abre nada.</span>
      {#if errors.url}<span class="error"><CircleAlert size={13} />{errors.url}</span>{/if}
    </label>
    <Switch bind:checked={form.hidden}>Ocultar en la grilla y en la búsqueda</Switch>
    <dl class="kv">
      <dt>Tipo</dt>
      <dd>{KIND[editing.kind] ?? editing.kind}</dd>
      {#if editing.container}<dt>Container</dt><dd class="mono">{editing.container}{#if has("logs")} · <a href={logsHref(`unit:${editing.container}`)}>Ver logs</a>{/if}</dd>{/if}
      {#if editing.image}<dt>Imagen</dt><dd class="mono ellipsis">{editing.image}</dd>{/if}
      {#if editing.project}<dt>Compose</dt><dd class="mono">{editing.project}</dd>{/if}
      {#if editing.unit}<dt>Unit</dt><dd class="mono">{editing.unit}{#if has("logs")} · <a href={logsHref(`unit:${editing.unit}`)}>Ver logs</a>{/if}</dd>{/if}
      <dt>Ports</dt>
      <dd class="mono">{editing.ports.map((p) => `${p.port}/${p.proto}${p.scope === "local" ? " (local)" : ""}`).join(", ") || "—"}</dd>
      {#if editing.title}<dt>Título de la página</dt><dd class="ellipsis">{editing.title}</dd>{/if}
    </dl>
    {#snippet footer()}
      <span style="flex: 1"></span>
      <button class="btn" onclick={() => (editing = null)}>Cancelar</button>
      <button class="btn primary" onclick={save} disabled={saving}>{saving ? "Guardando…" : "Guardar"}</button>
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

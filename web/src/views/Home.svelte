<script lang="ts">
  // Hogar: lo que ve Home Assistant, en vivo y solo para mirar. Arriba los números, después
  // "Necesita atención" (integraciones caídas, sin dato, baterías, fuera de rango) y la casa
  // por áreas, con una tarjeta por dispositivo. Tocar una entidad abre su detalle.
  // La lista llega una vez y después se actualiza con home.states (solo lo que cambia).
  import { Search, House, ChevronDown, ChevronRight, Settings as SettingsIcon } from "@lucide/svelte";
  import PageHeader from "../components/PageHeader.svelte";
  import StatTile from "../components/StatTile.svelte";
  import Banner from "../components/Banner.svelte";
  import Empty from "../components/Empty.svelte";
  import StateBadge from "../components/StateBadge.svelte";
  import Select from "../components/Select.svelte";
  import EntityDrawer from "./home/EntityDrawer.svelte";
  import { get } from "../lib/api";
  import { resource } from "../lib/resource.svelte";
  import { subscribe } from "../lib/stream.svelte";
  import { tick } from "../lib/now.svelte";
  import { route, href, go } from "../lib/router.svelte";
  import { ago, agoShort, num } from "../lib/format";
  import { domainLabel, entityIcon, entityValue, noData, shortName, activeState } from "../lib/home";
  import type { HomeArea, HomeDevice, HomeEntity, HomeStatesDelta, HomeStatus, HomeSummary } from "../lib/types";
  import { tr } from "../lib/i18n";
  import { masonry } from "../lib/masonry";

  const status = resource(() => get<HomeStatus>("/api/home/status"), { every: 15_000 });
  const list = resource(() => get<HomeEntity[]>("/api/home/entities"), { every: 300_000 });
  const areas = resource(() => get<HomeArea[]>("/api/home/areas"), { every: 300_000 });
  const devices = resource(() => get<HomeDevice[]>("/api/home/devices"), { every: 300_000 });
  const summary = resource(() => get<HomeSummary>("/api/home/summary"), { every: 30_000 });
  $effect(() => subscribe<HomeStatus>("home.status", (s) => {
    status.set(s);
    if (s.state === "connected") {
      list.reload();
      areas.reload();
      devices.reload();
      summary.reload();
    }
  }));

  // Entidades en vivo: la lista de la API más los cambios de home.states.
  let ents = $state<Record<string, HomeEntity>>({});
  let listAt = 0;
  $effect(() => {
    if (list.data && list.at !== listAt) {
      listAt = list.at;
      const m: Record<string, HomeEntity> = {};
      for (const e of list.data) m[e.id] = e;
      ents = m;
    }
  });
  $effect(() =>
    subscribe<HomeStatesDelta>("home.states", (d) => {
      for (const e of d.changed) ents[e.id] = e;
      for (const id of d.removed) delete ents[id];
    }),
  );

  const st = $derived(status.data);
  const all = $derived(Object.values(ents));
  const devMap = $derived(new Map((devices.data ?? []).map((d) => [d.id, d])));
  const areaMap = $derived(new Map((areas.data ?? []).map((a) => [a.id, a])));
  const sum = $derived(summary.data);
  const intName = (d?: string) => (d ? (sum?.integrations[d] ?? d) : "");
  const until = (t: number, now: number) => {
    const s = Math.max(0, Math.round((t - now) / 1000));
    return s < 60 ? tr("en {0} s", s) : tr("en {0} min", Math.round(s / 60));
  };

  // ---------- filtros ----------
  let q = $state("");
  let domain = $state("");
  const area = $derived(route.parts[1] ?? "");
  const NO_AREA = "sin-area";

  const fold = (s: string) => s.normalize("NFD").replace(/\p{Diacritic}/gu, "").toLowerCase();
  const filtered = $derived.by(() => {
    const n = fold(q.trim());
    return all.filter((e) => {
      if (domain && e.domain !== domain) return false;
      if (area === NO_AREA ? !!e.area_id : area && e.area_id !== area) return false;
      if (n && !fold(`${e.name} ${e.id} ${e.integration ?? ""} ${devMap.get(e.device_id ?? "")?.name ?? ""}`).includes(n)) return false;
      return true;
    });
  });
  const domains = $derived.by(() => {
    const c = new Map<string, number>();
    for (const e of all) c.set(e.domain, (c.get(e.domain) ?? 0) + 1);
    return [...c.entries()].sort((a, b) => domainLabel(a[0]).localeCompare(domainLabel(b[0]), "es"));
  });
  const domainOptions = $derived([{ value: "", label: tr("Todos los tipos") }, ...domains.map(([d, n]) => ({ value: d, label: domainLabel(d), hint: `${d} · ${n}` }))]);

  const areaCounts = $derived.by(() => {
    const c = new Map<string, number>();
    for (const e of all) c.set(e.area_id || NO_AREA, (c.get(e.area_id || NO_AREA) ?? 0) + 1);
    return c;
  });

  // ---------- agrupado: área → dispositivo → entidades ----------
  interface Group {
    key: string;
    title: string;
    sub: string;
    device?: HomeDevice;
    main: HomeEntity[];
    extra: HomeEntity[];
  }
  interface Section {
    id: string;
    name: string;
    groups: Group[];
  }
  const byName = (a: { name: string }, b: { name: string }) => a.name.localeCompare(b.name, "es");
  const sections = $derived.by(() => {
    const secs = new Map<string, Map<string, HomeEntity[]>>();
    for (const e of filtered) {
      const a = e.area_id && areaMap.has(e.area_id) ? e.area_id : NO_AREA;
      const g = e.device_id && devMap.has(e.device_id) ? `d:${e.device_id}` : `x:${e.domain}`;
      if (!secs.has(a)) secs.set(a, new Map());
      const m = secs.get(a)!;
      if (!m.has(g)) m.set(g, []);
      m.get(g)!.push(e);
    }
    const out: Section[] = [];
    for (const [a, groups] of secs) {
      const gs: Group[] = [];
      for (const [key, es] of groups) {
        es.sort(byName);
        const dev = key.startsWith("d:") ? devMap.get(key.slice(2)) : undefined;
        // Las de diagnóstico y configuración van plegadas, salvo que no haya otras.
        let main = es.filter((e) => !e.category);
        let extra = es.filter((e) => !!e.category);
        if (!main.length) [main, extra] = [extra, []];
        gs.push({
          key,
          title: dev ? dev.name : domainLabel(key.slice(2)),
          sub: dev ? [dev.manufacturer, dev.model].filter(Boolean).join(" · ") : tr("Sin dispositivo"),
          device: dev,
          main,
          extra,
        });
      }
      gs.sort((x, y) => Number(!x.device) - Number(!y.device) || x.title.localeCompare(y.title, "es"));
      out.push({ id: a, name: a === NO_AREA ? tr("Sin área") : (areaMap.get(a)?.name ?? a), groups: gs });
    }
    out.sort((x, y) => Number(x.id === NO_AREA) - Number(y.id === NO_AREA) || x.name.localeCompare(y.name, "es"));
    return out;
  });

  let open = $state<Record<string, boolean>>({});
  // Tarjetas largas: se ven las primeras CARD_MAX entidades y el resto con "Ver todas". Si
  // quedarían afuera solo una o dos, se muestran todas (no vale la pena un botón por eso).
  let full = $state<Record<string, boolean>>({});
  const CARD_MAX = 8;
  const cut = (n: number) => n > CARD_MAX + 2;
  let selected = $state<string | null>(null);
  const sel = $derived(selected ? ents[selected] : undefined);

  // ---------- tiles (en vivo) ----------
  const unavailable = $derived(all.filter((e) => e.state === "unavailable").length);
  const lights = $derived(all.filter((e) => e.domain === "light"));
  const lightsOn = $derived(lights.filter((e) => e.state === "on").length);
  const unavailGroups = $derived((sum?.unavailable ?? []).filter((g) => g.unavailable > 0));
  const unavailNamed = $derived(unavailGroups.filter((g) => g.domain));

  // Un renglón por integración: sus config entries que no arrancan y sus entidades sin dato
  // juntas (antes salían por separado y una integración caída aparecía varias veces).
  type Failed = HomeSummary["integrations_failed"][number];
  type Unavail = HomeSummary["unavailable"][number];
  interface IntGroup {
    domain: string;
    name: string;
    entries: Failed[];
    unavail?: Unavail;
  }
  const intGroups = $derived.by(() => {
    const m = new Map<string, IntGroup>();
    const at = (domain: string, name: string) => {
      if (!m.has(domain)) m.set(domain, { domain, name, entries: [] });
      return m.get(domain)!;
    };
    for (const x of sum?.integrations_failed ?? []) at(x.domain, x.name).entries.push(x);
    for (const g of unavailGroups) at(g.domain, g.name).unavail = g;
    // Primero las que tienen config entries caídas, después las de más entidades sin dato.
    return [...m.values()].sort((a, b) => Number(!a.entries.length) - Number(!b.entries.length) || (b.unavail?.unavailable ?? 0) - (a.unavail?.unavailable ?? 0) || a.name.localeCompare(b.name, "es"));
  });

  const attentionCount = $derived(sum ? intGroups.length + sum.low_battery.length + sum.out_of_range.length + sum.problems.length + sum.stale.length : 0);
  const ENTRY_STATE: Record<string, string> = {
    setup_error: tr("Error al arrancar"),
    setup_retry: tr("Reintentando arrancar"),
    migration_error: tr("Error al migrar"),
    failed_unload: tr("No se pudo descargar"),
  };

  const connTone = $derived(!st ? "info" : st.state === "connected" ? "ok" : st.state === "connecting" ? "info" : st.state === "unconfigured" ? "warn" : "crit");
  const connLabel = $derived(
    !st ? tr("Cargando…") : st.state === "connected" ? tr("Conectado{0}", st.ha_version ? ` · HA ${st.ha_version}` : "") : st.state === "connecting" ? tr("Conectando…") : st.state === "unconfigured" ? tr("Sin configurar") : st.state === "auth_invalid" ? tr("Token rechazado") : tr("Sin conexión"),
  );
  const missing = $derived(st?.missing ?? []);
  const hasData = $derived(all.length > 0);
  const staleNote = $derived(st && st.state !== "connected" && st.last_data ? tr("datos de {0}", ago(st.last_data, tick.now)) : "");
</script>

<PageHeader title={tr("Hogar")} sub={tr("Lo que ve Home Assistant, en vivo. Solo para mirar.")}>
  <StateBadge tone={connTone} label={connLabel} title={st?.user ? tr("Usuario de HA: {0}{1}", st.user.name, st.user.is_admin ? tr(" (administrador)") : "") : undefined} />
  {#if st?.configured}
    <label class="inbox search">
      <Search size={14} />
      <input placeholder={tr("Buscar")} bind:value={q} aria-label={tr("Buscar entidades")} />
    </label>
    <div class="dom"><Select bind:value={domain} options={domainOptions} label={tr("Filtrar por tipo")} compact /></div>
  {/if}
</PageHeader>

{#if status.loading}
  <div class="tiles">{#each Array(5) as _, i (i)}<StatTile label="…" value={null} loading />{/each}</div>
{:else if status.error && !st}
  <Banner text={tr("No se pudo leer el estado de Hogar: {0}", status.error)} retry={status.reload} />
{:else if st && !st.configured}
  <div class="panel">
    <Empty icon={House} title={tr("Falta conectar Home Assistant")} text={tr("Sentinel lee Home Assistant con el token de un usuario. Alcanza con un usuario sin administrador: Sentinel solo mira, no prende ni apaga nada.")}>
      <ol class="steps">
        <li>{tr("En Home Assistant, creá un usuario para Sentinel (Configuración → Personas → Usuarios). No hace falta que sea administrador.")}</li>
        <li>{tr("Entrá a HA con ese usuario y andá a tu perfil → Seguridad → Tokens de acceso de larga duración → Crear token.")}</li>
        <li>{tr("Copiá el token y pegalo en Settings → Hogar → Token de acceso. Revisá que la URL sea la de HA vista desde este equipo.")}</li>
      </ol>
    </Empty>
    <div class="cta"><a class="btn sm primary" href={href("settings", "home")}><SettingsIcon size={13} /> {tr("Cargá el token en Settings → Hogar")}</a></div>
  </div>
{:else if st}
  {#if st.state === "auth_invalid"}
    <div class="gap"><Banner text={tr("Home Assistant rechazó el token. Puede que se haya borrado o vencido: creá uno nuevo y cargalo en Settings → Hogar.")} /></div>
  {:else if st.state === "error"}
    <div class="gap"><Banner text={tr("Sin conexión con Home Assistant: {0}. Se reintenta solo{1}.{2}", st.error, st.retry_at ? ` (${until(st.retry_at, tick.now)})` : '', staleNote ? tr(" Lo que se ve son {0}.", staleNote) : '')} retry={status.reload} /></div>
  {:else if st.state === "connecting" && !hasData}
    <div class="gap"><Banner tone="info" text={tr("Conectando con Home Assistant en {0}…", st.url)} /></div>
  {/if}
  {#if missing.length}
    <div class="gap">
      <Banner tone="warn">
        <div class="missing">
          <strong>{tr("El usuario de HA{0} no puede hacer todo. Lo que depende de esto no se muestra; lo demás anda.", st.user ? ` (${st.user.name})` : "")}</strong>
          <ul>
            {#each missing as x (x.command)}
              <li>
                {x.reason === "unauthorized" ? tr("No tiene permiso para") : x.reason === "unknown_command" ? tr("Esta versión de HA no deja") : tr("Falló")}
                {x.what || x.command}
                <span class="meta mono">{x.command}</span>
              </li>
            {/each}
          </ul>
        </div>
      </Banner>
    </div>
  {/if}

  <div class="tiles">
    <StatTile label={tr("Entidades")} help={tr("Entidades de Home Assistant que se muestran acá. Las ocultas (por HA o por Settings → Hogar → Ocultar) no cuentan.")} value={hasData ? { v: num(all.length), u: "" } : null} loading={list.loading} sub={sum?.hidden ? `${num(sum.hidden)} ${sum.hidden === 1 ? tr("oculta") : tr("ocultas")}` : undefined} stale={staleNote} />
    <StatTile label={tr("Dispositivos")} help={tr("Dispositivos del registro de HA que tienen alguna entidad visible.")} value={devices.data ? { v: num(devices.data.length), u: "" } : null} loading={devices.loading} sub={st.caps.devices ? (areas.data ? tr("en {0} áreas", num(areas.data.length)) : undefined) : tr("Sin permiso para verlos")} />
    <StatTile label={tr("No disponibles")} help={tr("Entidades en unavailable: HA no tiene dato porque el equipo o la integración no responde. Abajo, agrupadas por integración.")} value={hasData ? { v: num(unavailable), u: "" } : null} loading={list.loading} sub={unavailNamed.length ? tr("en {0}{1}", unavailNamed.slice(0, 2).map((g) => g.name).join(", "), unavailNamed.length > 2 ? tr(" y {0} más", unavailNamed.length - 2) : "") : unavailable ? undefined : hasData ? tr("Todo responde") : undefined} />
    <StatTile label={tr("Batería baja")} help={tr("Sensores de batería por debajo del umbral de Settings → Hogar, o binary_sensor de batería en on.")} value={sum ? { v: num(sum.low_battery.length), u: "" } : null} loading={summary.loading} sub={sum ? tr("menos de {0} %", num(sum.battery_low)) : undefined} />
    <StatTile label={tr("Luces prendidas")} help={tr("Entidades light en on, en vivo.")} value={hasData ? { v: num(lightsOn), u: "" } : null} loading={list.loading} sub={lights.length ? tr("de {0} luces", num(lights.length)) : hasData ? tr("No hay luces") : undefined} />
  </div>

  {#if sum}
    <section class="panel att">
      <div class="panel-head">
        <h2>{tr("Necesita atención")}</h2>
        {#if attentionCount}<span class="sub">{attentionCount} {attentionCount === 1 ? tr("cosa") : tr("cosas")}</span>{/if}
      </div>
      {#if !attentionCount}
        <div class="panel-body"><StateBadge tone="ok" label={tr("Nada para revisar: todo responde, las baterías están bien y los sensores en rango.")} /></div>
      {:else}
        <ul class="att-list">
          {#each intGroups as g (g.domain)}
            {@const key = `i:${g.domain}`}
            {@const u = g.unavail}
            {@const allDown = !!u && u.unavailable === u.total}
            {@const n = g.entries.length}
            <li class="grp">
              <button class="row btnrow" aria-expanded={!!open[key]} onclick={() => (open[key] = !open[key])}>
                {#if open[key]}<ChevronDown size={14} />{:else}<ChevronRight size={14} />{/if}
                <StateBadge tone={n || allDown ? "crit" : "warn"} label={n || allDown ? tr("Caída") : tr("No disponibles")} />
                <span class="what"><strong>{g.name}</strong>{#if g.domain && g.domain !== g.name.toLowerCase()}<span class="meta mono dom-id">{g.domain}</span>{/if}</span>
                <span class="meta ellipsis">
                  {[
                    n ? `${n} ${n === 1 ? tr("config entry no arranca") : tr("config entries no arrancan")}${n === 1 && g.entries[0].title ? ` (${g.entries[0].title})` : ""}` : "",
                    u ? (allDown ? tr("las {0} entidades sin dato", u.total) : tr("{0} de {1} entidades sin dato", u.unavailable, u.total)) + (u.unknown ? tr(", {0} sin valor todavía", u.unknown) : "") : "",
                    u ? tr("desde {0}", ago(u.since, tick.now)) : "",
                  ]
                    .filter(Boolean)
                    .join(" · ")}
                </span>
              </button>
              {#if open[key]}
                <ul class="sub-list">
                  {#each g.entries as x, i (i)}
                    <li class="entry">
                      <StateBadge tone="crit" label={ENTRY_STATE[x.state] ?? x.state} />
                      <span><strong>{x.title || x.name}</strong> <span class="meta">{x.reason ?? tr("La integración no arrancó")}</span></span>
                    </li>
                  {/each}
                  {#if u}
                    {#if n}<li class="sub-label section-label">{tr("Entidades sin dato")}</li>{/if}
                    {#each u.entities as r (r.id)}
                      <li><button class="link" onclick={() => (selected = r.id)}>{r.name}</button> <span class="meta mono">{r.id}</span> <span class="meta">{r.state === "unknown" ? tr("sin dato") : tr("no disponible")} {ago(r.last_changed, tick.now)}</span></li>
                    {/each}
                  {/if}
                </ul>
              {/if}
            </li>
          {/each}
          {#each sum.low_battery as r (r.id)}
            <li class="row">
              <span></span>
              <StateBadge tone="warn" label={tr("Batería baja")} />
              <button class="what link" onclick={() => (selected = r.id)}>{r.device || r.name}</button>
              <span class="meta"><span class="num">{r.num != null ? `${num(r.num)} %` : tr("en on")}</span>{r.device ? ` · ${r.name}` : ""}</span>
            </li>
          {/each}
          {#each sum.out_of_range as r (r.id)}
            <li class="row">
              <span></span>
              <StateBadge tone="warn" label={tr("Fuera de rango")} />
              <button class="what link" onclick={() => (selected = r.id)}>{r.name}</button>
              <span class="meta"><span class="num">{r.num != null ? num(r.num, 1) : r.state} {r.unit ?? ""}</span> {tr("· regla")} <span class="mono">{r.rule}</span></span>
            </li>
          {/each}
          {#each sum.problems as r (r.id)}
            <li class="row">
              <span></span>
              <StateBadge tone="crit" label={tr("Problema")} />
              <button class="what link" onclick={() => (selected = r.id)}>{r.name}</button>
              <span class="meta">{tr("desde {0}", ago(r.last_changed, tick.now))}</span>
            </li>
          {/each}
          {#each sum.stale as r (r.id)}
            <li class="row">
              <span></span>
              <StateBadge tone="warn" label={tr("Sin actualizar")} />
              <button class="what link" onclick={() => (selected = r.id)}>{r.name}</button>
              <span class="meta">{tr("último dato {0} (más de {1} h)", ago(r.last_updated, tick.now), num(sum.stale_hours))}</span>
            </li>
          {/each}
        </ul>
      {/if}
    </section>
  {/if}

  {#if st.caps.areas && areas.data?.length}
    <nav class="areas" aria-label={tr("Áreas")}>
      <a href={href("hogar")} data-keep-scroll class="area" aria-current={!area ? "page" : undefined}>{tr("Todas")} <span class="meta num">{all.length}</span></a>
      {#each areas.data as a (a.id)}
        <a href={href("hogar", a.id)} data-keep-scroll class="area" aria-current={area === a.id ? "page" : undefined} title={a.floor ? tr("Piso: {0}", a.floor) : undefined}>{a.name} <span class="meta num">{areaCounts.get(a.id) ?? 0}</span></a>
      {/each}
      {#if areaCounts.get(NO_AREA)}
        <a href={href("hogar", NO_AREA)} data-keep-scroll class="area" aria-current={area === NO_AREA ? "page" : undefined}>{tr("Sin área")} <span class="meta num">{areaCounts.get(NO_AREA)}</span></a>
      {/if}
    </nav>
  {:else if hasData && !st.caps.areas}
    <p class="meta note">{tr("Sin permiso para ver las áreas: las entidades se agrupan {0}.", st.caps.registry && st.caps.devices ? tr("por dispositivo") : tr("por tipo"))}</p>
  {/if}

  {#if list.loading}
    <div class="grid">{#each Array(6) as _, i (i)}<div class="panel"><span class="skeleton" style="height: 120px"></span></div>{/each}</div>
  {:else if list.error && !list.data}
    <Banner text={tr("No se pudo cargar la lista de entidades: {0}", list.error)} retry={list.reload} />
  {:else if !hasData}
    <div class="panel"><Empty icon={House} title={tr("Todavía no hay entidades")} text={tr("Aparecen cuando Sentinel se conecta a Home Assistant.")} /></div>
  {:else if !sections.length}
    <div class="panel">
      <Empty title={tr("Nada para mostrar")} text={q ? tr("Ninguna entidad coincide con \"{0}\".", q) : tr("No hay entidades con este filtro.")} />
      {#if area || domain || q}<div class="cta"><button class="btn sm" onclick={() => { q = ""; domain = ""; go("hogar"); }}>{tr("Ver todo")}</button></div>{/if}
    </div>
  {:else}
    {#each sections as s (s.id)}
      <section class="area-sec">
        {#if st.caps.areas && (sections.length > 1 || !area)}<h2 class="section-label">{s.name}</h2>{/if}
        <div class="grid devs" use:masonry>
          {#each s.groups as g (g.key)}
            {@const k = `${s.id}/${g.key}`}
            <div class="panel card">
              <div class="card-head">
                <div class="titles">
                  <span class="name ellipsis" title={g.title}>{g.title}</span>
                  <span class="meta">{g.sub}</span>
                </div>
                {#if g.device?.unavailable}<StateBadge tone={g.device.unavailable >= g.device.entities ? "crit" : "warn"} label={g.device.unavailable >= g.device.entities ? "Offline" : tr("{0} sin dato", g.device.unavailable)} title={g.device.unavailable >= g.device.entities ? tr("Ninguna entidad del dispositivo tiene dato: HA no lo ve") : undefined} />{/if}
              </div>
              <ul class="ents">
                {#each [...(cut(g.main.length) && !full[k] ? g.main.slice(0, CARD_MAX) : g.main), ...(open[k] ? g.extra : [])] as e (e.id)}
                  {@const Icon = entityIcon(e)}
                  {@const v = entityValue(e)}
                  <li>
                    <button class="ent" class:nodata={noData(e.state)} onclick={() => (selected = e.id)} title={e.id}>
                      <span class="eic" class:on={activeState(e.state)}><Icon size={15} /></span>
                      <span class="ename">{shortName(e.name, g.device?.name)}</span>
                      <span class="eval ellipsis" class:num={e.num != null} title={v.u ? `${v.v} ${v.u}` : v.v}>{v.v}{#if v.u}<span class="unit"> {v.u}</span>{/if}</span>
                      <span class="eago meta" title={tr("Último cambio {0}", ago(e.last_changed, tick.now))}>{agoShort(e.last_changed, tick.now)}</span>
                    </button>
                  </li>
                {/each}
              </ul>
              {#if cut(g.main.length) || g.extra.length}
                <div class="foot">
                  {#if cut(g.main.length)}
                    <button class="more" aria-expanded={!!full[k]} onclick={() => (full[k] = !full[k])}>{full[k] ? tr("Ver menos") : tr("Ver todas ({0})", g.main.length)}</button>
                  {/if}
                  {#if g.extra.length}
                    <button class="more" aria-expanded={!!open[k]} onclick={() => (open[k] = !open[k])}>{open[k] ? tr("Ocultar diagnóstico y configuración") : tr("+{0} de diagnóstico y configuración", g.extra.length)}</button>
                  {/if}
                </div>
              {/if}
            </div>
          {/each}
        </div>
      </section>
    {/each}
  {/if}

  {#if sum?.recent.length}
    <section class="panel recent">
      <div class="panel-head"><h2>{tr("Últimos cambios")}</h2><span class="sub">{tr("sin contar sensores que miden")}</span></div>
      <ul>
        {#each sum.recent as c (c.id + c.ts)}
          {@const e = ents[c.id]}
          <li>
            <button class="link ellipsis" onclick={() => (selected = c.id)}>{c.name}</button>
            <span class="meta">{c.from ? `${e ? entityValue({ ...e, state: c.from, num: undefined }).v : c.from} → ` : ""}{e ? entityValue({ ...e, state: c.state, num: undefined }).v : c.state}</span>
            <span class="meta num">{ago(c.ts, tick.now)}</span>
          </li>
        {/each}
      </ul>
    </section>
  {/if}
{/if}

{#if selected}
  <EntityDrawer
    id={selected}
    base={sel}
    deviceName={sel?.device_id ? devMap.get(sel.device_id)?.name : undefined}
    areaName={sel?.area_id ? areaMap.get(sel.area_id)?.name : undefined}
    integrationName={intName(sel?.integration) || undefined}
    onclose={() => (selected = null)}
  />
{/if}

<style>
  .search {
    width: 200px;
    height: 28px;
  }
  .dom {
    width: 190px;
  }
  .gap {
    margin-bottom: 12px;
  }
  .tiles {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(180px, 1fr));
    gap: 12px;
    margin-bottom: 12px;
  }
  .steps {
    text-align: left;
    max-width: 60ch;
    margin: 4px 0 0;
    padding-left: 20px;
    font-size: 13px;
    color: var(--text-2);
    display: flex;
    flex-direction: column;
    gap: 6px;
  }
  .cta {
    display: flex;
    justify-content: center;
    padding: 0 16px 24px;
  }
  .cta .btn {
    text-decoration: none;
  }
  .missing ul {
    margin: 6px 0 0;
    padding-left: 18px;
    display: flex;
    flex-direction: column;
    gap: 2px;
  }
  .missing .mono {
    font-size: 11.5px;
    margin-left: 4px;
  }
  .att {
    margin-bottom: 16px;
  }
  .att-list,
  .sub-list,
  .ents,
  .recent ul {
    list-style: none;
    margin: 0;
    padding: 0;
  }
  .att-list {
    padding: 4px 0;
  }
  .row {
    display: grid;
    grid-template-columns: 14px 190px minmax(160px, max-content) minmax(0, 1fr);
    align-items: center;
    gap: 12px;
    padding: 6px 14px;
    font-size: 13px;
  }
  .btnrow {
    width: 100%;
    text-align: left;
    background: none;
    border: 0;
    color: inherit;
    font: inherit;
    cursor: pointer;
  }
  .btnrow:hover {
    background: var(--hover);
  }
  .what {
    min-width: 0;
  }
  .dom-id {
    margin-left: 6px;
    font-size: 11.5px;
  }
  .sub-list {
    padding: 2px 14px 8px 54px;
    display: flex;
    flex-direction: column;
    gap: 3px;
    font-size: 12.5px;
  }
  .sub-list .entry {
    display: flex;
    align-items: baseline;
    gap: 10px;
  }
  .sub-list .entry :global(.badge) {
    flex: none;
  }
  .sub-label {
    margin-top: 6px;
  }
  .link {
    background: none;
    border: 0;
    padding: 0;
    font: inherit;
    color: var(--text);
    cursor: pointer;
    text-align: left;
  }
  .link:hover {
    text-decoration: underline;
  }
  .areas {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
    margin-bottom: 14px;
  }
  .area {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    height: 26px;
    padding: 0 10px;
    border: 1px solid var(--line);
    border-radius: var(--radius-sm);
    color: var(--text-2);
    text-decoration: none;
    font-size: 13px;
  }
  .area:hover {
    border-color: var(--line-strong);
    color: var(--text);
    text-decoration: none;
  }
  .area[aria-current="page"] {
    background: var(--sel);
    border-color: var(--accent);
    color: var(--text);
  }
  .note {
    margin-bottom: 12px;
  }
  .area-sec {
    margin-bottom: 18px;
  }
  .area-sec .section-label {
    margin-bottom: 8px;
  }
  .grid {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(min(300px, 100%), 1fr));
    gap: 10px;
    align-items: start;
  }
  /* Masonry (lib/masonry.ts): filas de 2 px y el gap vertical lo pone cada tarjeta. */
  .devs {
    grid-auto-rows: 2px;
    row-gap: 0;
  }
  .card {
    display: flex;
    flex-direction: column;
    min-width: 0;
  }
  .card-head {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 10px 12px 6px;
  }
  .titles {
    display: flex;
    flex-direction: column;
    min-width: 0;
    flex: 1;
  }
  .name {
    font-weight: 600;
  }
  /* Fabricante · modelo: hasta dos renglones ("Raspberry Pi Ltd · Raspberry Pi 5 Model B…"). */
  .titles .meta {
    font-size: 12px;
    display: -webkit-box;
    -webkit-box-orient: vertical;
    -webkit-line-clamp: 2;
    line-clamp: 2;
    overflow: hidden;
    overflow-wrap: anywhere;
  }
  .ents {
    padding: 0 4px 6px;
  }
  .ent {
    display: grid;
    grid-template-columns: 22px minmax(0, 1fr) auto 30px;
    align-items: center;
    gap: 8px;
    width: 100%;
    min-height: 30px;
    padding: 4px 8px;
    border: 0;
    border-radius: var(--radius-sm);
    background: none;
    color: var(--text);
    font: inherit;
    font-size: 13px;
    line-height: 1.3;
    text-align: left;
    cursor: pointer;
  }
  .ent:hover {
    background: var(--hover);
  }
  /* Los nombres largos ("Last successful automatic backup size") pasan a un segundo renglón en
     vez de cortarse; más de dos, recién ahí "…". */
  .ename {
    white-space: normal;
    display: -webkit-box;
    -webkit-box-orient: vertical;
    -webkit-line-clamp: 2;
    line-clamp: 2;
    overflow-wrap: anywhere;
  }
  .eic {
    display: grid;
    place-items: center;
    color: var(--text-2);
  }
  .eic.on {
    color: var(--accent);
  }
  .eval {
    max-width: 180px;
    text-align: right;
  }
  .eval .unit {
    color: var(--text-3);
  }
  .eago {
    text-align: right;
    font-size: 11.5px;
  }
  .nodata .eval,
  .nodata .ename {
    color: var(--text-3);
  }
  .foot {
    display: flex;
    flex-wrap: wrap;
    gap: 4px 14px;
    margin: 0 12px 10px;
  }
  .more {
    background: none;
    border: 0;
    padding: 0;
    font: inherit;
    font-size: 12px;
    color: var(--text-2);
    cursor: pointer;
  }
  .more:hover {
    color: var(--text);
    text-decoration: underline;
  }
  .recent {
    margin-top: 4px;
  }
  .recent ul {
    padding: 4px 0;
  }
  .recent li {
    display: grid;
    grid-template-columns: minmax(0, 1fr) auto 90px;
    gap: 12px;
    padding: 5px 14px;
    font-size: 13px;
  }
  .recent li .num {
    text-align: right;
  }
  @media (max-width: 760px) {
    .row,
    .btnrow {
      grid-template-columns: 1fr;
      gap: 4px;
    }
    .search,
    .dom {
      width: 100%;
    }
  }
</style>

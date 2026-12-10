<script lang="ts">
  // Detalle de un equipo. Mientras está abierto se escucha hosts.detail.<id>: el server le
  // pide al agente el detalle (caro) solo si alguien lo está mirando.
  import { untrack } from "svelte";
  import { Search, ArrowDownUp, ChevronDown, ChevronRight } from "@lucide/svelte";
  import PageHeader from "../components/PageHeader.svelte";
  import StatTile from "../components/StatTile.svelte";
  import TimeChart from "../components/TimeChart.svelte";
  import Seg from "../components/Seg.svelte";
  import Banner from "../components/Banner.svelte";
  import Empty from "../components/Empty.svelte";
  import StateBadge from "../components/StateBadge.svelte";
  import Meter from "../components/Meter.svelte";
  import VirtualList from "../components/VirtualList.svelte";
  import { get } from "../lib/api";
  import { resource } from "../lib/resource.svelte";
  import { subscribe } from "../lib/stream.svelte";
  import { hostsLive, watchHosts } from "../lib/live.svelte";
  import { tick } from "../lib/now.svelte";
  import { href } from "../lib/router.svelte";
  import { has } from "../lib/app.svelte";
  import { logsHref } from "../lib/logs";
  import { bytes, bytesText, rate, rateText, pct, pctText, temp, watts, join, duration, num, toMs, day, hourMin, dayYear, ago } from "../lib/format";
  import { containerStatus, hostStatus, OS_LABEL } from "../lib/status";
  import type { HostDetail, HostFull, HostHistory, HostMetrics, HostRange, Sensor } from "../lib/types";

  let { id }: { id: string } = $props();

  let range = $state<HostRange>("24h");
  // svelte-ignore state_referenced_locally
  const full = resource(() => get<HostFull>(`/api/hosts/${encodeURIComponent(id)}`));
  // svelte-ignore state_referenced_locally
  const history = resource(() => get<HostHistory>(`/api/hosts/${encodeURIComponent(id)}/history?range=${range}`), { every: 60_000 });
  let detail = $state<HostDetail | null>(null);
  let detailTs = $state(0);
  // Línea de referencia del gráfico de temperatura (las alertas configurables llegan en v0.6).
  const tempWarn = 80;

  $effect(() => watchHosts([id]));
  $effect(() =>
    subscribe<HostDetail>(`hosts.detail.${id}`, (d, ev) => {
      detail = d;
      detailTs = ev.ts;
    }),
  );
  $effect(() => {
    if (!detail && full.data?.detail) {
      detail = full.data.detail;
      detailTs = toMs(full.data.detail_ts);
    }
  });

  const live = $derived(hostsLive[id]);
  const host = $derived(live?.host ?? full.data?.host ?? null);
  const m = $derived<HostMetrics | null>(live?.metrics ?? full.data?.host.metrics ?? null);
  const st = $derived(host ? hostStatus(host, tick.now) : null);
  const detailStale = $derived(detailTs > 0 && tick.now - detailTs > Math.max(3 * (host?.interval ?? 10), 15) * 1000);

  // ---------- historia ----------
  const hp = $derived(history.data?.points ?? []);
  // Mientras no hay historia, cada dato en vivo del equipo vuelve a pedirla (como mucho cada
  // 30 s): el primer punto por minuto aparece sin esperar el refresco de 60 s.
  $effect(() => {
    if (live?.host.last_seen && hp.length < 2 && !history.busy && Date.now() - history.at > 30_000) untrack(() => history.reload());
  });
  const hx = $derived(hp.map((p) => toMs(p.t)));
  // Temperatura: CPU y GPU en el mismo gráfico (misma unidad); cada una solo si tiene datos.
  // Los colores siguen a la entidad, como en el de potencia: CPU --s1, GPU --s2.
  const tempChart = $derived.by(() => {
    const ys: (number | null)[][] = [];
    const series: { label: string; color: string }[] = [];
    if (hp.some((p) => p.temp != null)) {
      ys.push(hp.map((p) => p.temp));
      series.push({ label: "CPU", color: "--s1" });
    }
    if (hp.some((p) => p.gpu_temp != null)) {
      ys.push(hp.map((p) => p.gpu_temp));
      series.push({ label: "GPU", color: "--s2" });
    }
    return { ys, series };
  });
  const fmtX = $derived((ms: number) => (range === "1h" || range === "24h" ? hourMin(ms) : range === "7d" ? `${day(ms)} ${hourMin(ms)}` : dayYear(ms)));

  // ---------- RAM ----------
  const RAM_LABEL: Record<string, string> = { so: "Sistema", contenedores: "Contenedores", apps: "Programas", otros: "Otros", cache: "Caché" };
  const RAM_COLOR: Record<string, string> = { so: "--s1", contenedores: "--s2", apps: "--s3", otros: "--s4", cache: "--s-other" };
  /** "unit:containerd.service" → "containerd", "unit:app-touchkio.scope" → "touchkio". */
  const ramName = (k: string) =>
    k
      .replace(/^unit:/, "")
      .replace(/\.(service|scope|slice)$/, "")
      .replace(/^app-/, "");
  const ramParts = $derived.by(() => {
    if (!detail?.ram || !m) return [];
    // Lo que vale 0 no se muestra; las claves que no son de la lista fija (unidades de
    // systemd, por ejemplo "unit:containerd.service") toman los colores que quedan libres.
    const keys = Object.keys(detail.ram)
      .filter((k) => detail!.ram![k] > 0)
      .sort((a, b) => (a === "cache" ? 1 : b === "cache" ? -1 : 0));
    const free = ["--s5", "--s6", "--s7"];
    let extra = 0;
    const parts = keys.map((k) => ({ key: k, label: RAM_LABEL[k] ?? ramName(k), color: RAM_COLOR[k] ?? free[extra++] ?? "--s-other", bytes: detail!.ram![k] }));
    const used = parts.reduce((a, p) => a + p.bytes, 0);
    const rest = m.ram_total - used;
    return [...parts, ...(rest > 0 ? [{ key: "libre", label: "Libre", color: "", bytes: rest }] : [])];
  });

  // ---------- procesos ----------
  let procQ = $state("");
  let procSort = $state<"cpu" | "rss">("cpu");
  const procs = $derived(
    (detail?.procs ?? [])
      .filter((p) => !procQ || `${p.name} ${p.pid} ${p.container ?? ""}`.toLowerCase().includes(procQ.toLowerCase()))
      .sort((a, b) => (procSort === "cpu" ? b.cpu - a.cpu : b.rss - a.rss)),
  );

  const root = $derived(detail?.disks.find((d) => d.mount === "/" || d.mount === "C:") ?? null);
  const coreMax = $derived(detail ? Math.max(...detail.cores, 0) : 0);

  // ---------- sensores ----------
  // Linux nombra los sensores "<chip> <entrada>": "it8689_70020407 temp3" → grupo "it8689",
  // fila "temp3". Los nombres que no empiezan con un chip (minúsculas, sin espacios, como
  // coretemp, nvme o acpitz) van sin título. Los que valen 0 (un ventilador parado, una
  // entrada sin sonda) no se muestran.
  const CHIP = /^[a-z][a-z0-9]*(?:[_-][0-9a-f]+)*$/;
  const sensorGroups = $derived.by(() => {
    const groups = new Map<string, { chip: string; rows: (Sensor & { label: string })[] }>();
    for (const x of detail?.sensors ?? []) {
      if (!x.value) continue;
      const sp = x.name.indexOf(" ");
      const first = sp > 0 ? x.name.slice(0, sp) : "";
      const chip = CHIP.test(first) ? first.split(/[_-]/)[0] : "";
      const label = chip ? x.name.slice(sp + 1) : x.name;
      if (!groups.has(chip)) groups.set(chip, { chip, rows: [] });
      groups.get(chip)!.rows.push({ ...x, label });
    }
    return [...groups.values()].sort((a, b) => (a.chip ? 1 : 0) - (b.chip ? 1 : 0));
  });

  // ---------- interfaces ----------
  // Primero las físicas y Tailscale; las de Docker (bridges br-*, docker0 y veth*) van
  // juntas en una fila que se expande.
  const isDocker = (n: string) => /^(br-|veth|docker)/.test(n);
  const ifRank = (n: string) => (/^(eth|en|wl|wlan|wi-?fi|ethernet)/i.test(n) ? 0 : /^tailscale/i.test(n) ? 1 : n === "lo" ? 3 : 2);
  const ifaces = $derived(
    (detail?.ifaces ?? [])
      .filter((f) => !isDocker(f.name))
      .sort((a, b) => ifRank(a.name) - ifRank(b.name) || a.name.localeCompare(b.name)),
  );
  const dockerIfaces = $derived((detail?.ifaces ?? []).filter((f) => isDocker(f.name)));
  let showDocker = $state(false);
</script>

<PageHeader
  title={host?.name ?? id}
  sub={host ? `${OS_LABEL[host.os] ?? host.os} · ${host.arch}${m ? ` · encendido hace ${duration(m.uptime)}` : ""}` : undefined}
  back={{ href: href("equipos"), label: "Equipos" }}
>
  {#if st}<StateBadge tone={st.tone} label={st.label} />{/if}
  {#if has("logs")}<a class="btn sm" href={logsHref(`host:${id}`)}>Ver logs</a>{/if}
</PageHeader>

{#if full.error && !full.data}
  <Banner text={full.error.includes("404") || full.error.includes("No existe") ? `No hay ningún equipo "${id}".` : `No se pudo cargar el equipo: ${full.error}`} retry={full.reload} />
{:else}
  <div class="tiles" class:stale={host && !host.online}>
    <StatTile label="CPU" value={m && host?.online ? pct(m.cpu) : null} loading={full.loading} sub={m ? `carga ${num(m.load1, 2)}${detail?.cpu_name ? ` · ${detail.cpu_name}` : ""}` : undefined} />
    <StatTile label="RAM" value={m && host?.online ? bytes(m.ram_used) : null} loading={full.loading} sub={m ? `de ${bytesText(m.ram_total)}${m.swap_total ? ` · swap ${bytesText(m.swap_used)}` : ""}` : undefined}>
      {#if m}<div class="tile-meter"><Meter value={m.ram_used} max={m.ram_total} label="RAM usada" height={4} /></div>{/if}
    </StatTile>
    <StatTile
      label="Temperatura"
      help="Temperatura de la CPU o del SoC, la que informa el equipo. Abajo, la de la GPU si tiene."
      value={m?.temp_c != null && host?.online ? temp(m.temp_c) : null}
      loading={full.loading}
      sub={[m?.gpu && host?.online ? `GPU ${join(temp(m.gpu.temp_c))}` : "", m?.fan_rpm != null ? `ventilador ${num(m.fan_rpm)} RPM` : ""].filter(Boolean).join(" · ") || undefined}
    />
    <StatTile
      label="Potencia"
      help="Del enchufe del equipo si tiene; si no, lo que informa el equipo (CPU y GPU)."
      value={host?.online ? watts(host.power_w) : null}
      loading={full.loading}
      sub={m ? [m.cpu_w != null ? `CPU ${join(watts(m.cpu_w))}` : "", m.gpu ? `GPU ${join(watts(m.gpu.power_w))}` : ""].filter(Boolean).join(" · ") || undefined : undefined}
    />
    <StatTile label="Red" value={m && host?.online ? rate(m.net_rx) : null} loading={full.loading} sub={m ? `bajada · subida ${rateText(m.net_tx)}` : undefined} />
    <StatTile label="Disco" value={m ? pct(m.disk_total ? (m.disk_used / m.disk_total) * 100 : null) : null} loading={full.loading} sub={m ? `${bytesText(m.disk_used)} de ${bytesText(m.disk_total)}${root ? ` · ${root.mount}` : ""}` : undefined}>
      {#if m}<div class="tile-meter"><Meter value={m.disk_used} max={m.disk_total} label="Disco usado" height={4} /></div>{/if}
    </StatTile>
  </div>

  {#if host && !host.online}
    <div class="gap"><Banner tone="warn" text="El equipo no manda datos {host.last_seen ? ago(host.last_seen, tick.now) : 'desde hace un rato'}. Lo que ves es lo último que llegó." /></div>
  {/if}

  <section class="panel gap">
    <div class="panel-head">
      <h2>Historia</h2>
      <span class="grow"></span>
      <Seg bind:value={range} label="Rango de la historia" options={[{ value: "1h", label: "1 h" }, { value: "24h", label: "24 h" }, { value: "7d", label: "7 d" }, { value: "30d", label: "30 d" }]} />
    </div>
    <div class="panel-body charts">
      {#if history.loading}
        <span class="skeleton" style="height: 180px"></span>
      {:else if history.error && !history.data}
        <Banner text="No se pudo cargar la historia: {history.error}" retry={history.reload} />
      {:else if hp.length < 2}
        <Empty
          title="Todavía no hay historia"
          text={hp.length === 1 && range !== "1h"
            ? `Hay un solo punto en este rango (${range === "24h" ? "uno cada 10 minutos" : range === "7d" ? "uno por hora" : "uno cada 6 horas"}): el gráfico aparece con el segundo. En 1 h se ve antes.`
            : "Se guarda un punto por minuto desde que el equipo empezó a mandar datos."}
        />
      {:else}
        <div>
          <h3 class="ch">CPU y RAM</h3>
          <TimeChart label="CPU y RAM en porcentaje" x={hx} ys={[hp.map((p) => p.cpu), hp.map((p) => (p.ram_used != null && p.ram_total ? (p.ram_used / p.ram_total) * 100 : null))]} series={[{ label: "CPU", color: "--s1" }, { label: "RAM", color: "--s2" }]} height={170} yMax={100} fmtY={(v) => num(v)} fmtTip={(v) => pctText(v, 1)} {fmtX} unit="%" />
        </div>
        {#if tempChart.series.length}
        <div>
          <h3 class="ch">Temperatura</h3>
          <TimeChart label="Temperatura de la CPU y de la GPU" x={hx} ys={tempChart.ys} series={tempChart.series} height={170} yMin={20} threshold={{ value: tempWarn, label: `${tempWarn} °C` }} fmtY={(v) => num(v)} fmtTip={(v) => join(temp(v))} {fmtX} unit="°C" />
        </div>
        {/if}
        {#if hp.some((p) => p.cpu_w != null || p.gpu_w != null)}
        <div>
          <h3 class="ch">Potencia de CPU y GPU</h3>
          <TimeChart label="Potencia de CPU y GPU que informa el equipo" x={hx} ys={[hp.map((p) => p.cpu_w), hp.map((p) => p.gpu_w)]} series={[{ label: "CPU", color: "--s1" }, { label: "GPU", color: "--s2" }]} height={170} fmtY={(v) => num(v)} fmtTip={(v) => join(watts(v))} {fmtX} unit="W" />
        </div>
        {/if}
      {/if}
    </div>
  </section>

  {#if !detail}
    <section class="panel gap">
      <Empty
        title={host?.online ? "Esperando el detalle" : "Sin detalle"}
        text={host?.online ? "Núcleos, procesos, discos y contenedores llegan mientras mirás este equipo. Si no aparecen en unos segundos, el agente puede ser de una versión vieja." : "El detalle se pide al equipo mientras lo mirás, y ahora no responde."}
      />
    </section>
  {:else}
    {#if detailStale}<div class="gap"><Banner tone="warn" text="El detalle no se actualiza {ago(detailTs, tick.now)}." /></div>{/if}
    <div class="two gap" class:stale={detailStale}>
      <section class="panel">
        <div class="panel-head">
          <h2>Núcleos</h2>
          <span class="sub">{detail.cores.length} · el más cargado al {pctText(coreMax)}</span>
        </div>
        <div class="panel-body cores">
          {#each detail.cores as c, i (i)}
            <div class="core" title="Núcleo {i}: {pctText(c, 1)}">
              <span class="idx mono">{i}</span>
              <Meter value={c} label="Núcleo {i}" height={5} />
              <span class="num val">{pctText(c)}</span>
            </div>
          {/each}
        </div>
      </section>

      <section class="panel">
        <div class="panel-head">
          <h2>Memoria</h2>
          {#if m}<span class="sub">{bytesText(m.ram_used)} de {bytesText(m.ram_total)}</span>{/if}
        </div>
        <div class="panel-body">
          {#if ramParts.length && m}
            <div class="segbar" role="img" aria-label="Uso de la memoria: {ramParts.map((p) => `${p.label} ${bytesText(p.bytes)}`).join(', ')}">
              {#each ramParts as p (p.key)}
                <span class="segp" class:free={!p.color} style="flex: {p.bytes} 1 0; {p.color ? `background: var(${p.color})` : ''}" title="{p.label}: {bytesText(p.bytes)}"></span>
              {/each}
            </div>
            <ul class="ram-legend">
              {#each ramParts as p (p.key)}
                <li>
                  <span class="key" class:free={!p.color} style={p.color ? `background: var(${p.color})` : ""}></span>
                  <span>{p.label}</span>
                  <span class="num">{bytesText(p.bytes)}</span>
                  <span class="num meta">{pctText((p.bytes / m.ram_total) * 100)}</span>
                </li>
              {/each}
            </ul>
          {:else}
            <p class="muted">El equipo no informa el desglose de la memoria.</p>
          {/if}
        </div>
      </section>
    </div>

    {#if m?.gpu}
      {@const g = m.gpu}
      <section class="panel gap">
        <div class="panel-head"><h2>GPU</h2><span class="sub">{g.name}</span></div>
        <div class="panel-body gpu">
          <div><span class="ml">Uso</span><span class="num mv">{pctText(g.util)}</span><Meter value={g.util} label="Uso de la GPU" height={4} /></div>
          <div><span class="ml">Memoria</span><span class="num mv">{bytesText(g.mem_used)} <span class="meta">de {bytesText(g.mem_total)}</span></span><Meter value={g.mem_used} max={g.mem_total} label="Memoria de la GPU" height={4} /></div>
          <div><span class="ml">Temperatura</span><span class="num mv">{join(temp(g.temp_c))}</span></div>
          <div><span class="ml">Potencia</span><span class="num mv">{join(watts(g.power_w))}</span></div>
          {#if g.fan_pct != null}<div><span class="ml">Ventilador</span><span class="num mv">{pctText(g.fan_pct)}</span></div>{/if}
        </div>
      </section>
    {/if}

    <section class="panel gap">
      <div class="panel-head">
        <h2>Procesos</h2>
        <span class="sub">{procs.length} de los que más usan</span>
        <span class="grow"></span>
        <label class="inbox filter">
          <Search size={13} />
          <input placeholder="Filtrar por nombre, PID o contenedor" bind:value={procQ} aria-label="Filtrar procesos" />
        </label>
      </div>
      <div class="proc-head" role="row">
        <span>PID</span>
        <span>Nombre</span>
        <span>Contenedor</span>
        <button class="sort" class:on={procSort === "cpu"} onclick={() => (procSort = "cpu")} aria-pressed={procSort === "cpu"}>CPU <ArrowDownUp size={11} /></button>
        <button class="sort" class:on={procSort === "rss"} onclick={() => (procSort = "rss")} aria-pressed={procSort === "rss"}>RAM <ArrowDownUp size={11} /></button>
      </div>
      {#if procs.length}
        <VirtualList items={procs} key={(p) => p.pid} rowHeight={30} height={300}>
          {#snippet row(p)}
            <div class="proc" role="row">
              <span class="num meta">{p.pid}</span>
              <span class="ellipsis">{p.name}</span>
              <span class="ellipsis muted">{p.container ?? ""}</span>
              <span class="num r">{pctText(p.cpu, 1)}</span>
              <span class="num r">{bytesText(p.rss)}</span>
            </div>
          {/snippet}
        </VirtualList>
      {:else}
        <p class="panel-body muted">{procQ ? `Ningún proceso coincide con "${procQ}".` : "El equipo no informó procesos."}</p>
      {/if}
    </section>

    {#if detail.containers.length}
      <section class="panel gap">
        <div class="panel-head">
          <h2>Contenedores</h2>
          <span class="sub">{detail.containers.filter((c) => c.state === "running").length} andando de {detail.containers.length}</span>
        </div>
        <div class="table-wrap">
          <table class="data">
            <thead><tr><th>Nombre</th><th>Estado</th><th>Imagen</th><th class="r">CPU</th><th class="r">RAM</th><th class="r">Red ↓</th><th class="r">Red ↑</th><th class="r">Hace</th></tr></thead>
            <tbody>
              {#each detail.containers as c (c.id)}
                {@const cs = containerStatus(c.state, c.health)}
                <tr>
                  <td>{c.name}</td>
                  <td><StateBadge tone={cs.tone} label={cs.label} /></td>
                  <td class="mono muted ellipsis img">{c.image}</td>
                  <td class="r">{pctText(c.cpu, 1)}</td>
                  <td class="r">{bytesText(c.mem)}</td>
                  <td class="r">{rateText(c.net_rx)}</td>
                  <td class="r">{rateText(c.net_tx)}</td>
                  <td class="r">{c.uptime ? duration(c.uptime) : "—"}</td>
                </tr>
              {/each}
            </tbody>
          </table>
        </div>
      </section>
    {/if}

    <div class="gap">
      <section class="panel">
        <div class="panel-head"><h2>Discos</h2></div>
        <div class="table-wrap">
          <table class="data">
            <thead><tr><th>Montaje</th><th>Uso</th><th class="r">Libre</th><th class="r">Lectura</th><th class="r">Escritura</th></tr></thead>
            <tbody>
              {#each detail.disks as d (d.mount)}
                <tr>
                  <td><span class="mono">{d.mount}</span> <span class="meta">{d.dev} · {d.fs}</span></td>
                  <td class="use"><Meter value={d.used} max={d.total} label="Uso de {d.mount}" height={5} /><span class="num">{pctText(d.total ? (d.used / d.total) * 100 : 0)}</span></td>
                  <td class="r">{bytesText(d.total - d.used)}</td>
                  <td class="r">{rateText(d.read)}</td>
                  <td class="r">{rateText(d.write)}</td>
                </tr>
              {/each}
            </tbody>
          </table>
        </div>
      </section>

    </div>

    {#if sensorGroups.length}
      <section class="panel gap">
        <div class="panel-head"><h2>Sensores</h2></div>
        <div class="panel-body sensors">
          {#each sensorGroups as g (g.chip)}
            <div class="sgroup">
              {#if g.chip}<h3 class="section-label">{g.chip}</h3>{/if}
              <table class="data">
                <tbody>
                  {#each g.rows as s (s.name)}
                    <tr>
                      <td>{s.label}</td>
                      <td class="r">{s.kind === "voltage" ? num(s.value, 2) : num(s.value)} <span class="unit">{s.unit}</span></td>
                      <td class="tone">
                        {#if s.kind === "temp" && s.value >= tempWarn}<StateBadge tone="warn" label="Alta" />{/if}
                      </td>
                    </tr>
                  {/each}
                </tbody>
              </table>
            </div>
          {/each}
        </div>
      </section>
    {/if}

    <section class="panel gap">
      <div class="panel-head"><h2>Interfaces de red</h2></div>
      <div class="table-wrap">
        <table class="data">
          <thead><tr><th>Nombre</th><th>Estado</th><th>IPs</th><th class="r">Bajada</th><th class="r">Subida</th></tr></thead>
          <tbody>
            {#snippet ifrow(f: (typeof ifaces)[number], sub = false)}
              <tr class:sub>
                <td class="mono">{f.name}</td>
                <td><StateBadge tone={f.up ? "ok" : "off"} label={f.up ? "Conectada" : "Desconectada"} /></td>
                <td class="mono muted">{f.ips?.join(", ") || "—"}</td>
                <td class="r">{rateText(f.rx)}</td>
                <td class="r">{rateText(f.tx)}</td>
              </tr>
            {/snippet}
            {#each ifaces as f (f.name)}{@render ifrow(f)}{/each}
            {#if dockerIfaces.length}
              <tr class="group">
                <td colspan="3">
                  <button class="expander" onclick={() => (showDocker = !showDocker)} aria-expanded={showDocker}>
                    {#if showDocker}<ChevronDown size={14} />{:else}<ChevronRight size={14} />{/if}
                    {dockerIfaces.length} {dockerIfaces.length === 1 ? "red" : "redes"} de Docker
                  </button>
                </td>
                <td class="r">{rateText(dockerIfaces.reduce((a, f) => a + f.rx, 0))}</td>
                <td class="r">{rateText(dockerIfaces.reduce((a, f) => a + f.tx, 0))}</td>
              </tr>
              {#if showDocker}
                {#each dockerIfaces as f (f.name)}{@render ifrow(f, true)}{/each}
              {/if}
            {/if}
          </tbody>
        </table>
      </div>
    </section>
  {/if}
{/if}

<style>
  .tiles {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(180px, 1fr));
    gap: 12px;
    margin-bottom: 12px;
  }
  .tile-meter {
    margin-top: 6px;
  }
  .gap {
    margin-bottom: 12px;
  }
  .two {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(380px, 1fr));
    gap: 12px;
    align-items: start;
  }
  .sensors {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(240px, 1fr));
    gap: 14px 24px;
    align-items: start;
  }
  .sgroup .section-label {
    margin-bottom: 4px;
  }
  .sgroup table.data td {
    padding-left: 0;
  }
  .sgroup table.data td.r {
    padding-right: 0;
  }
  tr.group td {
    color: var(--text-2);
  }
  tr.sub td:first-child {
    padding-left: 30px;
  }
  .expander {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    color: var(--text-2);
    font-weight: 550;
  }
  .expander:hover {
    color: var(--text);
  }
  .charts {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(340px, 1fr));
    gap: 18px 20px;
  }
  .ch {
    font-size: 12.5px;
    font-weight: 550;
    color: var(--text-2);
    margin-bottom: 6px;
  }
  .cores {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(118px, 1fr));
    gap: 8px 14px;
  }
  .core {
    display: grid;
    grid-template-columns: 18px 1fr 38px;
    align-items: center;
    gap: 6px;
    font-size: 12px;
  }
  .core .idx {
    color: var(--text-3);
    font-size: 11px;
  }
  .core .val {
    text-align: right;
  }
  .core .num {
    text-align: right;
  }
  .segbar {
    display: flex;
    gap: 2px;
    height: 10px;
    margin-bottom: 14px;
  }
  .segp {
    min-width: 2px;
    border-radius: 2px;
  }
  .segp:first-child {
    border-radius: 999px 2px 2px 999px;
  }
  .segp:last-child {
    border-radius: 2px 999px 999px 2px;
  }
  .segp.free,
  .key.free {
    background: var(--surface-3);
    box-shadow: inset 0 0 0 1px var(--line-strong);
  }
  .ram-legend {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
    gap: 6px;
    font-size: 13px;
  }
  .ram-legend li {
    display: grid;
    grid-template-columns: 10px 1fr auto 44px;
    gap: 8px;
    align-items: center;
  }
  .ram-legend .key {
    width: 10px;
    height: 10px;
    border-radius: 2px;
  }
  .ram-legend .num {
    text-align: right;
  }
  .gpu {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(150px, 1fr));
    gap: 14px 20px;
  }
  .gpu > div {
    display: flex;
    flex-direction: column;
    gap: 3px;
  }
  .ml {
    font-size: 12px;
    color: var(--text-2);
  }
  .mv {
    font-size: 17px;
  }
  .filter {
    width: 280px;
    height: 28px;
  }
  .proc-head,
  .proc {
    display: grid;
    grid-template-columns: 70px minmax(120px, 1.4fr) minmax(80px, 1fr) 80px 90px;
    gap: 10px;
    align-items: center;
    padding: 0 14px;
    font-size: 13px;
  }
  .proc {
    height: 100%;
    border-bottom: 1px solid var(--line);
  }
  .proc:hover {
    background: var(--hover);
  }
  .proc-head {
    height: 32px;
    font-size: 12px;
    font-weight: 550;
    color: var(--text-2);
    border-bottom: 1px solid var(--line);
  }
  .sort {
    display: inline-flex;
    align-items: center;
    justify-content: flex-end;
    gap: 4px;
    color: var(--text-2);
    font-weight: 550;
  }
  .sort.on {
    color: var(--text);
    text-decoration: underline;
    text-decoration-color: var(--accent);
    text-underline-offset: 4px;
  }
  .r {
    text-align: right;
  }
  .img {
    max-width: 260px;
  }
  .use {
    display: flex;
    align-items: center;
    gap: 8px;
    min-width: 140px;
  }
  .use .num {
    width: 38px;
    text-align: right;
    font-size: 12px;
  }
  .tone {
    width: 70px;
  }
</style>

<script lang="ts">
  // Detalle de un equipo. Mientras está abierto se escucha hosts.detail.<id>: el server le
  // pide al agente el detalle (caro) solo si alguien lo está mirando.
  import { untrack } from "svelte";
  import { Search, ArrowDownUp, ArrowUp, ArrowDown, ChevronDown, ChevronRight } from "@lucide/svelte";
  import PageHeader from "../components/PageHeader.svelte";
  import StatTile from "../components/StatTile.svelte";
  import TimeChart from "../components/TimeChart.svelte";
  import Seg from "../components/Seg.svelte";
  import Banner from "../components/Banner.svelte";
  import Empty from "../components/Empty.svelte";
  import StateBadge from "../components/StateBadge.svelte";
  import DeviceDetail from "./DeviceDetail.svelte";
  import AgentVersion from "../components/AgentVersion.svelte";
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
  import { bytes, bytesText, rate, rateText, pct, pctText, temp, watts, join, duration, num, toMs, day, hourMin, dayYear, ago, shortCpu } from "../lib/format";
  import { containerStatus, hostStatus, OS_LABEL } from "../lib/status";
  import type { Container, HostDetail, HostFull, HostHistory, HostMetrics, HostRange, Sensor } from "../lib/types";
  import { tr } from "../lib/i18n";

  let { id }: { id: string } = $props();

  let range = $state<HostRange>("24h");
  // svelte-ignore state_referenced_locally
  const full = resource(() => get<HostFull>(`/api/hosts/${encodeURIComponent(id)}`));
  // svelte-ignore state_referenced_locally
  const history = resource(() => get<HostHistory>(`/api/hosts/${encodeURIComponent(id)}/history?range=${range}`), { every: 60_000 });
  let detail = $state<HostDetail | null>(null);
  let detailTs = $state(0);
  // Desde cuántos °C una temperatura es alta (setting hosts.temp_warn): línea de referencia del
  // gráfico y marca "Alta" en Sensores.
  const tempWarn = $derived(full.data?.temp_warn ?? 80);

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
  const isDevice = $derived(host?.kind === "device");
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
  const ramPct = $derived(hp.map((p) => (p.ram_used != null && p.ram_total ? (p.ram_used / p.ram_total) * 100 : null)));
  const hx = $derived(hp.map((p) => toMs(p.t)));
  // Temperatura: CPU y GPU en el mismo gráfico (misma unidad); cada una solo si tiene datos.
  // Los colores siguen a la entidad, como en el de potencia: CPU --s1, GPU --s2.
  const tempChart = $derived.by(() => {
    const ys: (number | null)[][] = [];
    const series: { label: string; color: string }[] = [];
    if (hp.some((p) => p.temp != null)) {
      ys.push(hp.map((p) => p.temp));
      series.push({ label: isDevice ? "Chip" : "CPU", color: "--s1" });
    }
    if (hp.some((p) => p.gpu_temp != null)) {
      ys.push(hp.map((p) => p.gpu_temp));
      series.push({ label: "GPU", color: "--s2" });
    }
    return { ys, series };
  });
  const fmtX = $derived((ms: number) => (range === "1h" || range === "24h" ? hourMin(ms) : range === "7d" ? `${day(ms)} ${hourMin(ms)}` : dayYear(ms)));
  // Potencia: la del enchufe del equipo (si tiene) y la de CPU y GPU que informa el equipo.
  const powerChart = $derived.by(() => {
    const ys: (number | null)[][] = [];
    const series: { label: string; color: string }[] = [];
    if (hp.some((p) => p.w != null)) {
      ys.push(hp.map((p) => p.w ?? null));
      series.push({ label: tr("Enchufe"), color: "--s3" });
    }
    if (hp.some((p) => p.cpu_w != null)) {
      ys.push(hp.map((p) => p.cpu_w));
      series.push({ label: "CPU", color: "--s1" });
    }
    if (hp.some((p) => p.gpu_w != null)) {
      ys.push(hp.map((p) => p.gpu_w));
      series.push({ label: "GPU", color: "--s2" });
    }
    return { ys, series };
  });

  // ---------- RAM ----------
  // Las partes de la barra suman la RAM (lo que falta es libre). "unit:" (Linux) y "proc:"
  // (Windows) son los que más usan, ya contados dentro de las partes: van en una lista
  // aparte. "commit" y "commit_limit" (Windows) son la memoria comprometida, que no es RAM.
  const RAM_LABEL: Record<string, string> = {
    so: tr("Sistema"),
    contenedores: "Containers",
    docker: "Docker",
    servicios: tr("Servicios"),
    sesiones: tr("Sesiones"),
    procesos: tr("Procesos"),
    apps: tr("Programas"),
    otros: tr("Otros"),
    kernel: tr("Kernel y resto"),
    modificada: tr("Modificada"),
    cache: "Cache",
  };
  const RAM_COLOR: Record<string, string> = { so: "--s1", contenedores: "--s2", docker: "--s3", servicios: "--s1", sesiones: "--s4", procesos: "--s2", apps: "--s3", otros: "--s4", kernel: "--s5", modificada: "--s6", cache: "--s-other" };
  const RAM_HELP: Record<string, string> = {
    kernel: tr("Lo que está en uso y no es de un grupo de arriba: kernel, drivers, memoria compartida entre programas."),
    modificada: tr("Páginas que hay que escribir al disco antes de poder reusarlas. Cuenta como en uso."),
    cache: tr("Caché de disco (en Windows, la lista en espera): no cuenta como en uso y se libera sola."),
  };
  const ORDER = ["so", "contenedores", "docker", "servicios", "sesiones", "procesos", "apps", "otros", "kernel", "modificada", "cache"];
  const isTop = (k: string) => k.startsWith("unit:") || k.startsWith("proc:");
  /** "unit:containerd.service" → "containerd", "unit:app-touchkio.scope" → "touchkio", "proc:chrome.exe" → "chrome". */
  const ramName = (k: string) =>
    k
      .replace(/^(unit|proc):/, "")
      .replace(/\.(service|scope|slice|exe)$/i, "")
      .replace(/^app-/, "");
  const ramParts = $derived.by(() => {
    if (!detail?.ram || !m) return [];
    const ram = detail.ram;
    const keys = Object.keys(ram)
      .filter((k) => ram[k] > 0 && !isTop(k) && !k.startsWith("commit"))
      .sort((a, b) => (ORDER.indexOf(a) + 1 || 99) - (ORDER.indexOf(b) + 1 || 99));
    const parts = keys.map((k) => ({ key: k, label: RAM_LABEL[k] ?? k, color: RAM_COLOR[k] ?? "--s7", bytes: ram[k], help: RAM_HELP[k] ?? "" }));
    const used = parts.reduce((a, p) => a + p.bytes, 0);
    const rest = m.ram_total - used;
    return [...parts, ...(rest > 0 ? [{ key: "libre", label: tr("Libre"), color: "", bytes: rest, help: "" }] : [])];
  });
  const ramTop = $derived(
    Object.entries(detail?.ram ?? {})
      .filter(([k, v]) => isTop(k) && v > 0)
      .sort((a, b) => b[1] - a[1])
      .map(([k, v]) => ({ key: k, label: ramName(k), bytes: v })),
  );
  const commit = $derived(detail?.ram?.commit ? { used: detail.ram.commit, limit: detail.ram.commit_limit ?? 0 } : null);

  // ---------- procesos ----------
  let procQ = $state("");
  let procSort = $state<"cpu" | "rss">("cpu");
  const procs = $derived(
    (detail?.procs ?? [])
      .filter((p) => !procQ || `${p.name} ${p.pid} ${p.container ?? ""}`.toLowerCase().includes(procQ.toLowerCase()))
      .sort((a, b) => (procSort === "cpu" ? b.cpu - a.cpu : b.rss - a.rss)),
  );

  // ---------- containers ----------
  // Sin tocar un encabezado, el orden de Docker. El primer clic pone arriba lo que más interesa
  // (el mayor consumo, los que tienen problemas o la A); el segundo da vuelta el orden.
  type CtCol = "name" | "state" | "image" | "cpu" | "mem" | "net_rx" | "net_tx" | "uptime";
  const CT_COLS: { col: CtCol; label: string; text?: boolean }[] = [
    { col: "name", label: tr("Nombre"), text: true },
    { col: "state", label: tr("Estado"), text: true },
    { col: "image", label: tr("Imagen"), text: true },
    { col: "cpu", label: "CPU" },
    { col: "mem", label: "RAM" },
    { col: "net_rx", label: "RX" },
    { col: "net_tx", label: "TX" },
    { col: "uptime", label: "Uptime" },
  ];
  let ctSort = $state<{ col: CtCol; asc: boolean } | null>(null);
  const setCtSort = (col: CtCol, text = false) => (ctSort = ctSort?.col === col ? { col, asc: !ctSort.asc } : { col, asc: text });
  const TONES = ["crit", "warn", "info", "ok", "off"];
  const stateRank = (c: Container) => TONES.indexOf(containerStatus(c.state, c.health).tone);
  const containers = $derived.by(() => {
    const list = detail?.containers ?? [];
    if (!ctSort) return list;
    const { col, asc } = ctSort;
    const cmp = (a: Container, b: Container) =>
      col === "state" ? stateRank(a) - stateRank(b) : col === "name" || col === "image" ? a[col].localeCompare(b[col], "es", { numeric: true }) : a[col] - b[col];
    // A igual valor, por nombre: los que están en 0 no cambian de lugar entre sí.
    return [...list].sort((a, b) => (asc ? cmp(a, b) : cmp(b, a)) || a.name.localeCompare(b.name));
  });

  const root = $derived(detail?.disks.find((d) => d.mount === "/" || d.mount === "C:") ?? null);
  const coreMax = $derived(detail ? Math.max(...detail.cores, 0) : 0);

  // ---------- sensores ----------
  // Linux nombra los sensores "<chip> <entrada>": "nct6798 temp3" → grupo "nct6798",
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
  sub={host ? `${OS_LABEL[host.os] ?? host.os} · ${host.arch}${m ? ` · uptime ${duration(m.uptime)}` : ""}` : undefined}
  back={{ href: href("hosts"), label: "Hosts" }}
>
  {#if st}<StateBadge tone={st.tone} label={st.label} />{/if}
  {#if host && !isDevice}<AgentVersion {host} />{/if}
  {#if has("logs")}<a class="btn sm" href={logsHref(`host:${id}`)}>{tr("Ver logs")}</a>{/if}
</PageHeader>

{#snippet historyPanel()}
  <section class="panel gap">
    <div class="panel-head wrap">
      <h2>{tr("Historia")}</h2>
      <span class="grow"></span>
      <Seg bind:value={range} label={tr("Rango de la historia")} options={[{ value: "1h", label: "1 h" }, { value: "24h", label: "24 h" }, { value: "7d", label: "7 d" }, { value: "30d", label: "30 d" }, { value: "12m", label: "12 m" }]} />
    </div>
    <div class="panel-body charts">
      {#if history.loading}
        <span class="skeleton" style="height: 180px"></span>
      {:else if history.error && !history.data}
        <Banner text={tr("No se pudo cargar la historia: {0}", history.error)} retry={history.reload} />
      {:else if hp.length < 2}
        <Empty
          title={tr("Todavía no hay historia")}
          text={hp.length === 1 && range !== "1h"
            ? tr("Hay un solo punto en este rango ({0}): el gráfico aparece con el segundo. En 1 h se ve antes.", range === "24h" ? tr("uno cada 10 minutos") : range === "7d" ? tr("uno por hora") : range === "30d" ? tr("uno cada 6 horas") : tr("uno por día"))
            : tr("Se guarda un punto por minuto desde que el host empezó a mandar datos.")}
        />
      {:else}
        <div>
          {#if isDevice}
          <h3 class="ch">RAM</h3>
          <TimeChart label={tr("RAM en porcentaje")} x={hx} ys={[ramPct]} series={[{ label: "RAM", color: "--s2" }]} height={170} yMax={100} fmtY={(v) => num(v)} fmtTip={(v) => pctText(v, 1)} {fmtX} unit="%" />
          {:else}
          <h3 class="ch">{tr("CPU y RAM")}</h3>
          <TimeChart label={tr("CPU y RAM en porcentaje")} x={hx} ys={[hp.map((p) => p.cpu), ramPct]} series={[{ label: "CPU", color: "--s1" }, { label: "RAM", color: "--s2" }]} height={170} yMax={100} fmtY={(v) => num(v)} fmtTip={(v) => pctText(v, 1)} {fmtX} unit="%" />
          {/if}
        </div>
        {#if tempChart.series.length}
        <div>
          <h3 class="ch">Temp</h3>
          <TimeChart label={tr("Temperatura de la CPU y de la GPU")} x={hx} ys={tempChart.ys} series={tempChart.series} height={170} yMin={20} threshold={{ value: tempWarn, label: `${tempWarn} °C` }} fmtY={(v) => num(v)} fmtTip={(v) => join(temp(v))} {fmtX} unit="°C" />
        </div>
        {/if}
        {#if powerChart.series.length}
        <div>
          <h3 class="ch">{tr("Potencia")}</h3>
          <TimeChart label={tr("Potencia del enchufe del host y de CPU y GPU que informa el host")} x={hx} ys={powerChart.ys} series={powerChart.series} height={170} fmtY={(v) => num(v)} fmtTip={(v) => join(watts(v))} {fmtX} unit="W" />
        </div>
        {/if}
      {/if}
    </div>
  </section>
{/snippet}

{#if full.error && !full.data}
  <Banner text={full.error.includes("404") || full.error.includes("No existe") ? tr("No hay ningún host \"{0}\".", id) : tr("No se pudo cargar el host: {0}", full.error)} retry={full.reload} />
{:else if host && isDevice}
  <DeviceDetail {host} history={historyPanel} />
{:else}
  <div class="tiles" class:stale={host && !host.online}>
    <StatTile
      label="CPU"
      value={m && host?.online ? pct(m.cpu) : null}
      loading={full.loading}
      sub={m ? [host?.os === "windows" ? "" : `load ${num(m.load1, 2)}`, detail?.cpu_name ? shortCpu(detail.cpu_name) : ""].filter(Boolean).join(" · ") || undefined : undefined}
      subTitle={detail?.cpu_name || undefined}
      oneLine
    />
    <StatTile label="RAM" value={m && host?.online ? bytes(m.ram_used) : null} loading={full.loading} sub={m ? tr("de {0}{1}", bytesText(m.ram_total), m.swap_total ? ` · swap ${bytesText(m.swap_used)}` : "") : undefined}>
      {#if m}<div class="tile-meter"><Meter value={m.ram_used} max={m.ram_total} label={tr("RAM usada")} height={4} /></div>{/if}
    </StatTile>
    <StatTile
      label="Temp"
      help={tr("Temperatura de la CPU o del SoC, la que informa el host. Abajo, la de la GPU si tiene.")}
      value={m?.temp_c != null && host?.online ? temp(m.temp_c) : null}
      loading={full.loading}
      sub={[m?.gpu && host?.online ? `GPU ${join(temp(m.gpu.temp_c))}` : "", m?.fan_rpm != null ? `fan ${num(m.fan_rpm)} RPM` : ""].filter(Boolean).join(" · ") || undefined}
    />
    <StatTile
      label={tr("Potencia")}
      help={tr("Del enchufe del host si tiene; si no, lo que informa el host (CPU y GPU).")}
      value={host?.online ? watts(host.power_w) : null}
      loading={full.loading}
      sub={m ? [m.cpu_w != null ? `CPU ${join(watts(m.cpu_w))}` : "", m.gpu ? `GPU ${join(watts(m.gpu.power_w))}` : ""].filter(Boolean).join(" · ") || undefined : undefined}
    />
    <StatTile label={tr("Red RX")} value={m && host?.online ? rate(m.net_rx) : null} loading={full.loading} sub={m ? `TX ${rateText(m.net_tx)}` : undefined} />
    <StatTile label={tr("Disco")} value={m ? pct(m.disk_total ? (m.disk_used / m.disk_total) * 100 : null) : null} loading={full.loading} sub={m ? tr("{0} de {1}{2}", bytesText(m.disk_used), bytesText(m.disk_total), root ? ` · ${root.mount}` : "") : undefined}>
      {#if m}<div class="tile-meter"><Meter value={m.disk_used} max={m.disk_total} label={tr("Disco usado")} height={4} /></div>{/if}
    </StatTile>
  </div>

  {#if host && !host.online}
    <div class="gap"><Banner tone="warn" text={tr("El host no manda datos {0}. Lo que ves es lo último que llegó.", host.last_seen ? ago(host.last_seen, tick.now) : tr("desde hace un rato"))} /></div>
  {/if}

  {@render historyPanel()}

  {#if !detail}
    <section class="panel gap">
      <Empty
        title={host?.online ? tr("Esperando el detalle") : tr("Sin detalle")}
        text={host?.online ? tr("Cores, procesos, discos y containers llegan mientras mirás este host. Si no aparecen en unos segundos, el agente puede ser de una versión vieja.") : tr("El detalle se pide al host mientras lo mirás, y ahora está offline.")}
      />
    </section>
  {:else}
    {#if detailStale}<div class="gap"><Banner tone="warn" text={tr("El detalle no se actualiza {0}.", ago(detailTs, tick.now))} /></div>{/if}
    {#snippet disksPanel()}
      <section class="panel">
        <div class="panel-head"><h2>{tr("Discos")}</h2></div>
        <div class="table-wrap">
          <table class="data disks">
            <thead><tr><th>{tr("Montaje")}</th><th>{tr("Uso")}</th><th class="r">{tr("Libre")}</th><th class="r">Read</th><th class="r">Write</th></tr></thead>
            <tbody>
              {#each detail?.disks ?? [] as d (d.mount)}
                <tr>
                  <td title="{d.dev} · {d.fs}"><span class="mono">{d.mount}</span> <span class="meta dmeta">{d.dev} · {d.fs}</span></td>
                  <td class="use"><Meter value={d.used} max={d.total} label={tr("Uso de {0}", d.mount)} height={5} /><span class="num">{pctText(d.total ? (d.used / d.total) * 100 : 0)}</span></td>
                  <td class="r wb">{bytesText(d.total - d.used)}</td>
                  <td class="r wr">{rateText(d.read)}</td>
                  <td class="r wr">{rateText(d.write)}</td>
                </tr>
              {/each}
            </tbody>
          </table>
        </div>
      </section>
    {/snippet}
    <!-- Dos columnas que terminan a la misma altura: a la izquierda Cores (y GPU), a la derecha
         Memoria (larga); Discos va en la que queda más corta. El último panel de cada columna se
         estira. -->
    <div class="two gap" class:stale={detailStale}>
      <div class="col">
        <section class="panel">
          <div class="panel-head">
            <h2>Cores</h2>
            <span class="sub">{tr("{0} · el más cargado al {1}", detail.cores.length, pctText(coreMax))}</span>
          </div>
          <div class="panel-body cores">
            {#each detail.cores as c, i (i)}
              <div class="core" title="Core {i}: {pctText(c, 1)}">
                <span class="idx mono">{i}</span>
                <Meter value={c} label="Core {i}" height={5} />
                <span class="num val">{pctText(c)}</span>
              </div>
            {/each}
          </div>
        </section>

        {#if m?.gpu}
          {@const g = m.gpu}
          <section class="panel">
            <div class="panel-head"><h2>GPU</h2><span class="sub">{g.name}</span></div>
            <div class="panel-body gpu">
              <div><span class="ml">{tr("Uso")}</span><span class="num mv">{pctText(g.util)}</span><Meter value={g.util} label={tr("Uso de la GPU")} height={4} /></div>
              <div><span class="ml">{tr("Memoria")}</span><span class="num mv">{bytesText(g.mem_used)} <span class="meta">{tr("de {0}", bytesText(g.mem_total))}</span></span><Meter value={g.mem_used} max={g.mem_total} label={tr("Memoria de la GPU")} height={4} /></div>
              <div><span class="ml">Temp</span><span class="num mv">{join(temp(g.temp_c))}</span></div>
              <div><span class="ml">{tr("Potencia")}</span><span class="num mv">{join(watts(g.power_w))}</span></div>
              {#if g.fan_pct != null}<div><span class="ml">Fan</span><span class="num mv">{pctText(g.fan_pct)}</span></div>{/if}
            </div>
          </section>
        {/if}
        {#if !m?.gpu}{@render disksPanel()}{/if}
      </div>
      <div class="col">
        <section class="panel">
          <div class="panel-head">
            <h2>{tr("Memoria")}</h2>
            {#if m}<span class="sub">{tr("{0} de {1}", bytesText(m.ram_used), bytesText(m.ram_total))}</span>{/if}
          </div>
          <div class="panel-body">
            {#if ramParts.length && m}
              <div class="segbar" role="img" aria-label={tr("Uso de la memoria: {0}", ramParts.map((p) => `${p.label} ${bytesText(p.bytes)}`).join(', '))}>
                {#each ramParts as p (p.key)}
                  <span class="segp" class:free={!p.color} style="flex: {p.bytes} 1 0; {p.color ? `background: var(${p.color})` : ''}" title="{p.label}: {bytesText(p.bytes)}"></span>
                {/each}
              </div>
              <ul class="ram-legend">
                {#each ramParts as p (p.key)}
                  <li title={p.help || undefined}>
                    <span class="key" class:free={!p.color} style={p.color ? `background: var(${p.color})` : ""}></span>
                    <span>{p.label}</span>
                    <span class="num">{bytesText(p.bytes)}</span>
                    <span class="num meta">{pctText((p.bytes / m.ram_total) * 100)}</span>
                  </li>
                {/each}
              </ul>
              {#if ramTop.length}
                <h3 class="section-label top-label">{tr("Los que más usan")}</h3>
                <ul class="ram-legend">
                  {#each ramTop as p (p.key)}
                    <li>
                      <span></span>
                      <span class="ellipsis">{p.label}</span>
                      <span class="num">{bytesText(p.bytes)}</span>
                      <span class="num meta">{pctText((p.bytes / m.ram_total) * 100)}</span>
                    </li>
                  {/each}
                </ul>
              {/if}
              {#if commit}
                <p class="muted commit" title={tr("Memoria que los programas reservaron y Windows garantiza (RAM más archivo de paginación). Si llega al límite, los programas no pueden pedir más.")}>
                  Commit: {bytesText(commit.used)}{commit.limit ? tr(" de {0}", bytesText(commit.limit)) : ""}
                </p>
              {/if}
            {:else}
              <p class="muted">{tr("El host no informa el desglose de la memoria.")}</p>
            {/if}
          </div>
        </section>
        {#if m?.gpu}{@render disksPanel()}{/if}
      </div>
    </div>

    <section class="panel gap procs">
      <div class="panel-head wrap">
        <h2>{tr("Procesos")}</h2>
        <span class="sub">{tr("{0} de los que más usan", procs.length)}</span>
        <span class="grow"></span>
        <label class="inbox filter">
          <Search size={13} />
          <input placeholder={tr("Nombre, PID o container")} bind:value={procQ} aria-label={tr("Filtrar procesos")} />
        </label>
      </div>
      <div class="proc-head" role="row">
        <span>PID</span>
        <span>{tr("Nombre")}</span>
        <span>Container</span>
        <button class="sort" class:on={procSort === "cpu"} onclick={() => (procSort = "cpu")} aria-pressed={procSort === "cpu"}>CPU <ArrowDownUp size={11} /></button>
        <button class="sort" class:on={procSort === "rss"} onclick={() => (procSort = "rss")} aria-pressed={procSort === "rss"}>RAM <ArrowDownUp size={11} /></button>
      </div>
      {#if procs.length}
        <VirtualList items={procs} key={(p) => p.pid} rowHeight={24} height={300}>
          {#snippet row(p)}
            <div class="proc" role="row" title="PID {p.pid}{p.container ? ` · ${p.container}` : ''}">
              <span class="num meta">{p.pid}</span>
              <span class="ellipsis">{p.name}</span>
              <span class="ellipsis muted">{p.container ?? ""}</span>
              <span class="num r">{pctText(p.cpu, 1)}</span>
              <span class="num r">{bytesText(p.rss)}</span>
            </div>
          {/snippet}
        </VirtualList>
      {:else}
        <p class="panel-body muted">{procQ ? tr("Ningún proceso coincide con \"{0}\".", procQ) : tr("El host no informó procesos.")}</p>
      {/if}
    </section>

    {#if detail.containers.length}
      <section class="panel gap">
        <div class="panel-head">
          <h2>Containers</h2>
          <span class="sub">{tr("{0} de {1} running", detail.containers.filter((c) => c.state === "running").length, detail.containers.length)}</span>
        </div>
        <div class="table-wrap">
          <table class="data containers">
            <thead>
              <tr>
                {#each CT_COLS as c (c.col)}
                  {@const on = ctSort?.col === c.col}
                  <th class:r={!c.text} aria-sort={on ? (ctSort?.asc ? "ascending" : "descending") : undefined}>
                    <button class="sort" class:on class:num={!c.text} onclick={() => setCtSort(c.col, c.text)}>
                      {c.label}<span class="arrow">{#if on}{#if ctSort?.asc}<ArrowUp size={11} />{:else}<ArrowDown size={11} />{/if}{/if}</span>
                    </button>
                  </th>
                {/each}
              </tr>
            </thead>
            <tbody>
              {#each containers as c (c.id)}
                {@const cs = containerStatus(c.state, c.health)}
                <tr>
                  <td>{c.name}</td>
                  <td><StateBadge tone={cs.tone} label={cs.label} /></td>
                  <td class="mono muted ellipsis img" title={c.image}>{c.image}</td>
                  <td class="r wp">{pctText(c.cpu, 1)}</td>
                  <td class="r wb">{bytesText(c.mem)}</td>
                  <td class="r wr">{rateText(c.net_rx)}</td>
                  <td class="r wr">{rateText(c.net_tx)}</td>
                  <td class="r">{c.uptime ? duration(c.uptime) : "—"}</td>
                </tr>
              {/each}
            </tbody>
          </table>
        </div>
      </section>
    {/if}


    {#if sensorGroups.length}
      <section class="panel gap">
        <div class="panel-head"><h2>{tr("Sensores")}</h2></div>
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
                        {#if s.kind === "temp" && s.value >= tempWarn}<StateBadge tone="warn" label={tr("Alta")} />{/if}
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
      <div class="panel-head"><h2>{tr("Interfaces de red")}</h2></div>
      <div class="table-wrap">
        <table class="data">
          <thead><tr><th>{tr("Nombre")}</th><th>{tr("Estado")}</th><th>IPs</th><th class="r">RX</th><th class="r">TX</th></tr></thead>
          <tbody>
            {#snippet ifrow(f: (typeof ifaces)[number], sub = false)}
              <tr class:sub>
                <td class="mono">{f.name}</td>
                <td><StateBadge tone={f.up ? "ok" : "off"} label={f.up ? "Up" : "Down"} /></td>
                <td class="mono muted">{f.ips?.join(", ") || "—"}</td>
                <td class="r wr">{rateText(f.rx)}</td>
                <td class="r wr">{rateText(f.tx)}</td>
              </tr>
            {/snippet}
            {#each ifaces as f (f.name)}{@render ifrow(f)}{/each}
            {#if dockerIfaces.length}
              <tr class="group">
                <td colspan="3">
                  <button class="expander" onclick={() => (showDocker = !showDocker)} aria-expanded={showDocker}>
                    {#if showDocker}<ChevronDown size={14} />{:else}<ChevronRight size={14} />{/if}
                    {tr("{0} {1} de Docker", dockerIfaces.length, dockerIfaces.length === 1 ? "red" : tr("redes"))}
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
    grid-template-columns: repeat(auto-fit, minmax(min(360px, 100%), 1fr));
    gap: 12px;
  }
  .col {
    container-type: inline-size;
    display: flex;
    flex-direction: column;
    gap: 12px;
    min-width: 0;
  }
  .col > :global(:last-child) {
    flex: 1;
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
    grid-template-columns: repeat(auto-fit, minmax(min(340px, 100%), 1fr));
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
    border-radius: 1px;
  }
  .segp:last-child {
    border-radius: 1px;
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
  .top-label {
    margin: 14px 0 6px;
  }
  .commit {
    margin-top: 12px;
    font-size: 12.5px;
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
  .wrap {
    flex-wrap: wrap;
  }
  .procs {
    container-type: inline-size;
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
    padding: 0 12px;
    font-size: 12px;
  }
  /* Como table.data: renglones de buffer, la fila del mouse como la CursorLine. */
  .proc {
    height: 100%;
  }
  .proc:hover {
    background: var(--sel);
  }
  .proc-head {
    height: 28px;
    font-size: 11px;
    font-weight: 500;
    letter-spacing: 0.04em;
    text-transform: uppercase;
    color: var(--text-3);
    border-bottom: 1px solid var(--line);
  }
  .sort {
    display: inline-flex;
    align-items: center;
    justify-content: flex-end;
    gap: 4px;
    color: inherit;
    font: inherit;
    letter-spacing: inherit;
    text-transform: inherit;
  }
  .sort.on {
    color: var(--text);
    text-decoration: underline;
    text-decoration-color: var(--accent);
    text-underline-offset: 4px;
  }
  /* La flecha tiene su lugar reservado; en las columnas de números va a la izquierda, así el
     título sigue alineado con los valores. */
  .arrow {
    display: inline-flex;
    width: 11px;
  }
  .containers .sort {
    vertical-align: middle;
  }
  .containers .sort:hover {
    color: var(--text);
  }
  .containers .sort.num {
    flex-direction: row-reverse;
  }
  /* Las filas se mueven solas al ordenar por consumo: que el scroll de la página no las siga. */
  .containers {
    overflow-anchor: none;
  }
  .r {
    text-align: right;
  }
  /* Lugar para el número más largo: si no, las columnas cambian de ancho con cada dato. */
  .wp {
    min-width: calc(7ch + 20px);
  }
  .wb {
    min-width: calc(9ch + 20px);
  }
  .wr {
    min-width: calc(11ch + 20px);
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
  /* Sin lugar para todo, el PID y el container quedan en el tooltip (el filtro los busca igual). */
  @container (max-width: 520px) {
    .proc-head,
    .proc {
      grid-template-columns: minmax(0, 1fr) 62px 76px;
    }
    .proc-head > :nth-child(1),
    .proc-head > :nth-child(3),
    .proc > :nth-child(1),
    .proc > :nth-child(3) {
      display: none;
    }
    .filter {
      width: 100%;
    }
  }
  /* En una columna angosta el disco y el sistema de archivos quedan en el tooltip. */
  @container (max-width: 700px) {
    .dmeta {
      display: none;
    }
  }
  @container (max-width: 460px) {
    .disks td,
    .disks th {
      padding-left: 6px;
      padding-right: 6px;
    }
    .disks .use,
    .disks .r {
      min-width: 0;
    }
    .disks .use :global(.meter) {
      display: none;
    }
  }
</style>

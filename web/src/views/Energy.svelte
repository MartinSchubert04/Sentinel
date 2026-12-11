<script lang="ts">
  // Energía: consumo en vivo e historia (24 h, 7 d, 30 d, 12 m) de lo que miden los enchufes
  // (todos juntos o uno), con su costo, y la tabla por equipo. No es el consumo de toda la casa:
  // ese sale de la factura (Resumen y Facturas).
  import { Plug, Table2, ChartLine, ChartColumn } from "@lucide/svelte";
  import PageHeader from "../components/PageHeader.svelte";
  import StatTile from "../components/StatTile.svelte";
  import TimeChart, { type ChartSeries } from "../components/TimeChart.svelte";
  import Select from "../components/Select.svelte";
  import Seg from "../components/Seg.svelte";
  import Banner from "../components/Banner.svelte";
  import Empty from "../components/Empty.svelte";
  import StateBadge from "../components/StateBadge.svelte";
  import { get } from "../lib/api";
  import { resource } from "../lib/resource.svelte";
  import { power } from "../lib/live.svelte";
  import { tick } from "../lib/now.svelte";
  import { href } from "../lib/router.svelte";
  import { watts, kwh, money, moneyText, join, ago, toMs, num, pctText, clock, day, dayYear, month, hourMin, pointMs } from "../lib/format";
  import { deviceStatus } from "../lib/status";
  import type { Device, PowerHistory, PowerSummary, Range } from "../lib/types";
  import { tr } from "../lib/i18n";

  type R = "live" | Range;
  let device = $state(new URLSearchParams(location.hash.split("?")[1] ?? "").get("d") ?? "");
  let range = $state<R>("live");

  // Vistas del panel del gráfico por rango: el botón de la derecha las recorre en este orden y
  // la elegida se recuerda por rango en el navegador. Líneas es la potencia (W) en el tiempo;
  // Barras, la energía por día o por mes; Tabla, la de las barras (o la de las líneas en 24 h y 7 d).
  type View = "line" | "bars" | "table";
  const VIEWS: Record<Range, View[]> = { "24h": ["line", "table"], "7d": ["line", "table"], "30d": ["line", "bars", "table"], "12m": ["line", "bars", "table"] };
  const VIEW_META = { line: { label: tr("Líneas"), icon: ChartLine }, bars: { label: tr("Barras"), icon: ChartColumn }, table: { label: tr("Tabla"), icon: Table2 } };
  const VIEW_KEY = "sentinel.energy.view";
  function loadViews(): Partial<Record<Range, View>> {
    try {
      const v = JSON.parse(localStorage.getItem(VIEW_KEY) ?? "{}");
      return v && typeof v === "object" ? v : {};
    } catch {
      return {};
    }
  }
  let views = $state(loadViews());
  const view = $derived.by<View>(() => {
    if (range === "live") return "line";
    const v = views[range];
    return v && VIEWS[range].includes(v) ? v : VIEWS[range][0];
  });
  const nextView = $derived(range === "live" ? null : VIEWS[range][(VIEWS[range].indexOf(view) + 1) % VIEWS[range].length]);
  function cycleView() {
    if (range === "live" || !nextView) return;
    views = { ...views, [range]: nextView };
    try {
      localStorage.setItem(VIEW_KEY, JSON.stringify(views));
    } catch {
      // Sin localStorage (modo privado): la vista vale hasta recargar.
    }
  }
  /** 30 d y 12 m: las barras son energía por día o mes; las líneas, potencia de otra consulta. */
  const long = $derived(range === "30d" || range === "12m");

  const devices = resource(() => get<Device[]>("/api/power/devices"), { every: 60_000 });
  const summary = resource(() => get<PowerSummary>("/api/power/summary"), { every: 60_000 });
  const history = resource(() => (range === "live" ? Promise.resolve(null) : get<PowerHistory>(`/api/power/history?device=${encodeURIComponent(device)}&range=${range}`)), {
    every: 120_000,
  });
  // En vivo: los últimos 15 minutos guardados (uno por minuto) para no arrancar vacío; lo que
  // llega por el stream sigue desde ahí.
  const seed = resource(() => (range === "live" ? get<PowerHistory>(`/api/power/history?device=${encodeURIComponent(device)}&range=15m`) : Promise.resolve(null)));
  // Líneas en 30 d (cada 2 h) y 12 m (por día): potencia promedio y máxima, solo si se ven.
  const line = resource(
    () => (long && view === "line" ? get<PowerHistory>(`/api/power/history?device=${encodeURIComponent(device)}&range=${range}&view=power`) : Promise.resolve(null)),
    { every: 120_000 },
  );
  const lineOk = $derived(!!line.data && line.data.range === range && line.data.device === device);

  /** Lo que miden los enchufes, todos juntos: no es toda la casa (eso es la factura). */
  const ALL = tr("Total medido");


  const meta = $derived(devices.data ?? power.meta);
  const options = $derived([{ value: "", label: ALL, hint: tr("La suma de los enchufes") }, ...meta.map((d) => ({ value: d.id, label: d.name, hint: d.host_id ? tr("Enchufe del host {0}", d.host_id) : tr("Enchufe") }))]);
  const sel = $derived(meta.find((d) => d.id === device));
  const liveDev = $derived(power.devices.find((d) => d.id === device));
  const nowW = $derived(device ? (liveDev && liveDev.state === "ok" ? liveDev.w : null) : power.totalW);
  const stale = $derived(power.ts > 0 && tick.now - power.ts > 30_000 ? ago(power.ts, tick.now) : "");

  const today = $derived(device ? summary.data?.today.devices.find((d) => d.id === device) : summary.data?.today.total);
  const monthAmt = $derived(device ? summary.data?.month.devices.find((d) => d.id === device) : summary.data?.month.total);

  // ---------- datos del gráfico ----------

  const isBars = $derived(long && view !== "line");
  /** Lo que se está mirando sale de la consulta de líneas (30 d y 12 m). */
  const fromLine = $derived(long && view === "line");

  // La historia del rango tal cual (barras, tabla y los totales de arriba a la derecha).
  const hist = $derived.by(() => {
    const pts = history.data?.points ?? [];
    return { x: pts.map(pointMs), w: pts.map((p) => p.w), kwh: pts.map((p) => p.kwh), cost: pts.map((p) => p.cost) };
  });

  const chart = $derived.by(() => {
    if (range === "live") {
      const live = power.hist[device] ?? [];
      const first = live.length ? live[0].t : Infinity;
      const cut = (live.length ? live[live.length - 1].t : Date.now()) - 15 * 60_000;
      // Los minutos guardados van en el medio de su minuto; solo los de antes del primer dato en vivo.
      const old = (seed.data?.device === device ? seed.data.points : [])
        .map((p) => ({ t: pointMs(p) + 30_000, w: p.w, cpu: device ? (p.cpu_w ?? null) : null, gpu: device ? (p.gpu_w ?? null) : null }))
        .filter((p) => p.t < first - 5_000 && p.t >= cut);
      const h = [...old, ...live];
      const hasBd = h.some((p) => p.cpu != null);
      return {
        x: h.map((p) => p.t),
        w: h.map((p) => p.w),
        cpu: hasBd ? h.map((p) => p.cpu ?? null) : null,
        gpu: hasBd ? h.map((p) => p.gpu ?? null) : null,
        max: null,
      };
    }
    const pts = (fromLine ? (lineOk ? line.data?.points : null) : history.data?.points) ?? [];
    const hasBd = pts.some((p) => p.cpu_w != null);
    return {
      x: pts.map(pointMs),
      w: pts.map((p) => p.w),
      cpu: hasBd ? pts.map((p) => p.cpu_w ?? null) : null,
      gpu: hasBd ? pts.map((p) => p.gpu_w ?? null) : null,
      max: pts.some((p) => p.w_max != null) ? pts.map((p) => p.w_max ?? null) : null,
    };
  });

  const rest = $derived(
    chart.cpu ? chart.w.map((w, i) => (w == null ? null : Math.max(0, w - (chart.cpu![i] ?? 0) - (chart.gpu?.[i] ?? 0)))) : null,
  );

  // En 30 d y 12 m la línea es el promedio de cada bucket; el máximo (la hora más alta) es una
  // banda tenue del color del total, desde el promedio hasta el máximo.
  const series = $derived.by<ChartSeries[]>(() => {
    if (isBars) return [{ label: tr("Energía"), color: "--s1" }];
    const main: ChartSeries[] = [{ label: chart.cpu ? "Total" : tr("Potencia"), color: "--s1", fill: true }];
    if (chart.max) main.push({ label: chart.cpu ? tr("Total máx") : tr("Máx"), color: "--s1", band: true });
    if (chart.cpu) main.push({ label: "CPU", color: "--s2" }, { label: "GPU", color: "--s3" }, { label: tr("Resto"), color: "--s4" });
    return main;
  });
  const ys = $derived(isBars ? [hist.kwh] : [chart.w, ...(chart.max ? [chart.max] : []), ...(chart.cpu ? [chart.cpu, chart.gpu ?? [], rest ?? []] : [])]);

  // Los mismos totales en las tres vistas: siempre de la historia del rango (no de las líneas).
  const rangeTotal = $derived.by(() => {
    if (range === "live") return null;
    const k = hist.kwh.reduce<number>((a, b) => a + (b ?? 0), 0);
    const c = hist.cost.some((v) => v != null) ? hist.cost.reduce<number>((a, b) => a + (b ?? 0), 0) : null;
    return { kwh: k, cost: c };
  });

  /** Fecha de un punto de la historia del rango (barras y tabla). */
  const fmtHist = $derived((ms: number) => (range === "live" ? clock(ms) : range === "24h" ? hourMin(ms) : range === "7d" ? `${day(ms)} ${hourMin(ms)}` : range === "30d" ? dayYear(ms) : month(ms)));
  /** Fecha de un punto del gráfico: en las líneas de 30 d, día y hora; en las de 12 m, el día. */
  const fmtX = $derived((ms: number) => (fromLine ? (range === "30d" ? `${day(ms)} ${hourMin(ms)}` : dayYear(ms)) : fmtHist(ms)));
  const rangeLabel = $derived(
    {
      live: tr("Últimos 15 minutos, en vivo"),
      "24h": tr("Últimas 24 horas"),
      "7d": tr("Últimos 7 días"),
      "30d": fromLine ? tr("Últimos 30 días, cada 2 h") : tr("Últimos 30 días, por día"),
      "12m": fromLine ? tr("Últimos 12 meses, por día") : tr("Últimos 12 meses, por mes"),
    }[range],
  );
  const loadingChart = $derived(range === "live" ? seed.loading && chart.x.length < 2 : history.loading || (fromLine && !lineOk && !line.error));
  const busyChart = $derived(range !== "live" && (fromLine ? line.busy : history.busy));
  const chartErr = $derived(range === "live" ? "" : history.error || (fromLine ? line.error : ""));

  // ---------- tabla por equipo ----------

  const rows = $derived.by(() => {
    const s = summary.data;
    if (!s) return [];
    const totalMonth = s.month.total.kwh || 1;
    const ids = [...new Set([...s.month.devices.map((d) => d.id), ...s.today.devices.map((d) => d.id), ...meta.map((d) => d.id)])];
    const zero = { kwh: 0, cost: null };
    return ids
      .map((id) => {
        const m = meta.find((x) => x.id === id);
        const l = power.devices.find((x) => x.id === id);
        const mo = s.month.devices.find((d) => d.id === id);
        const td = s.today.devices.find((d) => d.id === id);
        const month = mo ?? zero;
        return { id, name: mo?.name ?? td?.name ?? m?.name ?? id, today: td ?? zero, month, kind: m?.kind, state: l?.state ?? m?.state ?? "unconfigured", w: l?.state === "ok" ? l.w : null, share: month.kwh / totalMonth };
      })
      .sort((a, b) => b.month.kwh - a.month.kwh);
  });

  function pick(id: string) {
    device = id;
    window.scrollTo({ top: 0 });
    document.querySelector(".content")?.scrollTo({ top: 0, behavior: "smooth" });
  }
</script>

<PageHeader title={tr("Energía")} sub={tr("Lo que miden los enchufes, en total y por equipo, con su costo. El consumo de toda la casa sale de la factura.")}>
  <div class="dev"><Select bind:value={device} {options} label={tr("Equipo o enchufe")} /></div>
  <Seg
    bind:value={range}
    label={tr("Rango de tiempo")}
    options={[
      { value: "live", label: "Live" },
      { value: "24h", label: "24 h" },
      { value: "7d", label: "7 d" },
      { value: "30d", label: "30 d" },
      { value: "12m", label: "12 m" },
    ]}
  />
</PageHeader>

{#if devices.data && devices.data.length === 0}
  <div class="panel">
    <Empty icon={Plug} title={tr("No hay enchufes configurados")} text={tr("Sentinel mide el consumo con enchufes inteligentes Tuya en la red local. Agregá uno con su IP, id y clave local.")} action={tr("Agregar un enchufe")} href={href("settings", "power")} />
  </div>
{:else}
  <div class="tiles">
    <StatTile
      label={tr("Ahora")}
      value={power.ready ? watts(nowW) : null}
      loading={!power.ready && !stale}
      {stale}
      sub={sel && liveDev && liveDev.state !== "ok" ? deviceStatus(liveDev.state).label : device ? sel?.name : `${ALL} (${meta.length} ${meta.length === 1 ? tr("enchufe") : tr("enchufes")})`}
      help={device ? undefined : tr("La suma de lo que miden los enchufes ahora. No es el consumo de toda la casa: ese sale de la factura.")}
    />
    <StatTile label={tr("Hoy")} value={today ? kwh(today.kwh) : null} loading={summary.loading} sub={today ? moneyText(today.cost) : undefined} help={tr("Desde las 0 h. El costo usa el precio marginal de la última factura.")} />
    <StatTile label={tr("Este mes")} value={monthAmt ? kwh(monthAmt.kwh) : null} loading={summary.loading} sub={monthAmt ? moneyText(monthAmt.cost) : undefined} />
    {#if !device}
      <StatTile
        label={tr("Proyección del mes")}
        help={tr("Lo que midieron los enchufes hasta hoy, llevado a los días que tiene el mes. No es la próxima factura: esa incluye toda la casa, cargos fijos e impuestos (Resumen y Facturas).")}
        value={summary.data ? (summary.data.forecast.cost != null ? money(summary.data.forecast.cost) : kwh(summary.data.forecast.kwh)) : null}
        prefix={summary.data?.forecast.cost != null}
        loading={summary.loading}
        sub={summary.data ? (summary.data.forecast.cost != null ? tr("{0} · solo lo medido", join(kwh(summary.data.forecast.kwh))) : tr("Sin precio: falta cargar una factura")) : undefined}
      />
    {:else}
      <StatTile
        label={tr("Parte del consumo del mes")}
        value={monthAmt && summary.data ? { v: num(summary.data.month.total.kwh ? (monthAmt.kwh / summary.data.month.total.kwh) * 100 : 0), u: "%" } : null}
        loading={summary.loading}
        sub={summary.data ? tr("de {0} medidos", join(kwh(summary.data.month.total.kwh))) : undefined}
      />
    {/if}
  </div>

  <section class="panel chart-panel">
    <div class="panel-head">
      <h2>{isBars ? tr("Energía") : tr("Potencia")} · {sel?.name ?? ALL}</h2>
      <span class="sub">{rangeLabel}</span>
      <span class="grow"></span>
      {#if rangeTotal}
        <span class="total num">{join(kwh(rangeTotal.kwh))}{#if rangeTotal.cost != null}<span class="meta"> · </span>{moneyText(rangeTotal.cost)}{/if}</span>
      {/if}
      {#if range !== "live" && nextView}
        {@const NextIcon = VIEW_META[nextView].icon}
        {@const all = VIEWS[range]}
        <button
          class="btn sm ghost"
          onclick={cycleView}
          aria-label={tr("Cambiar a la vista {0}", VIEW_META[nextView].label)}
          title={tr("Vista: {0} ({1} de {2}). Pasa a {3}.", VIEW_META[view].label, all.indexOf(view) + 1, all.length, VIEW_META[nextView].label)}
        >
          <NextIcon size={14} />
          {VIEW_META[nextView].label}
        </button>
      {/if}
    </div>
    <div class="panel-body">
      {#if chartErr}
        <div class="gap"><Banner text={tr("No se pudo cargar la historia: {0}", chartErr)} retry={history.error ? history.reload : line.reload} /></div>
      {/if}
      {#if loadingChart}
        <span class="skeleton" style="height: 260px"></span>
      {:else if (view === "table" ? hist.x.length : chart.x.length) < 2}
        <Empty
          title={range === "live" ? tr("Juntando datos") : tr("Sin datos en este rango")}
          text={range === "live" ? tr("No hay mediciones de los últimos 15 minutos. Llega un dato cada pocos segundos.") : tr("Todavía no hay mediciones guardadas para este equipo en este rango.")}
        />
      {:else if view === "table"}
        <div class="table-wrap" style="max-height: 320px">
          <table class="data">
            <thead><tr><th>{tr("Fecha")}</th><th class="r">{tr("Potencia media")}</th><th class="r">{tr("Energía")}</th><th class="r">{tr("Costo")}</th></tr></thead>
            <tbody>
              {#each hist.x as t, i (t)}
                <tr><td>{fmtHist(t)}</td><td class="r">{join(watts(hist.w[i]))}</td><td class="r">{join(kwh(hist.kwh[i]))}</td><td class="r">{moneyText(hist.cost[i])}</td></tr>
              {/each}
            </tbody>
          </table>
        </div>
      {:else}
        <div class:busy={busyChart}>
          <TimeChart
            label={tr("{0} de {1}: {2}", isBars ? tr("Energía") : tr("Potencia"), sel?.name ?? tr("los enchufes, sumados"), rangeLabel)}
            x={isBars ? hist.x : chart.x}
            {ys}
            {series}
            kind={isBars ? "bars" : "line"}
            height={280}
            fmtY={(v) => num(v)}
            fmtTip={isBars ? (v) => join(kwh(v)) : (v) => join(watts(v))}
            {fmtX}
            unit={isBars ? "kWh" : "W"}
            xRange={range === "live" ? [chart.x[chart.x.length - 1] - 15 * 60_000, chart.x[chart.x.length - 1]] : undefined}
          />
        </div>
      {/if}
    </div>
  </section>

  <section class="panel">
    <div class="panel-head">
      <h2>{tr("Por equipo")}</h2>
      <span class="sub">{tr("hoy y en lo que va del mes")}</span>
    </div>
    {#if summary.loading}
      <div class="panel-body"><span class="skeleton" style="height: 160px"></span></div>
    {:else if summary.error && !summary.data}
      <div class="panel-body"><Banner text={tr("No se pudo cargar el resumen: {0}", summary.error)} retry={summary.reload} /></div>
    {:else}
      <div class="table-wrap">
        <table class="data">
          <thead>
            <tr>
              <th>{tr("Equipo")}</th>
              <th>{tr("Estado")}</th>
              <th class="r">{tr("Ahora")}</th>
              <th class="r">{tr("Hoy")}</th>
              <th class="r">{tr("Hoy $")}</th>
              <th class="r">{tr("Mes")}</th>
              <th class="r">{tr("Mes $")}</th>
              <th>{tr("Parte del mes")}</th>
            </tr>
          </thead>
          <tbody>
            {#each rows as r (r.id)}
              {@const st = deviceStatus(r.state)}
              <tr class:selected={r.id === device}>
                <td><button class="linklike" onclick={() => pick(r.id)} title={tr("Ver {0} en el gráfico", r.name)}>{r.name}</button>{#if r.kind === "host"}<span class="meta"> {tr("· estimado")}</span>{/if}</td>
                <td><StateBadge tone={st.tone} label={st.label} /></td>
                <td class="r">{join(watts(r.w))}</td>
                <td class="r">{join(kwh(r.today.kwh))}</td>
                <td class="r">{moneyText(r.today.cost)}</td>
                <td class="r">{join(kwh(r.month.kwh))}</td>
                <td class="r">{moneyText(r.month.cost)}</td>
                <td class="share">
                  <span class="bar"><span style="width: {r.share * 100}%"></span></span>
                  <span class="num">{pctText(r.share * 100)}</span>
                </td>
              </tr>
            {/each}
          </tbody>
          {#if summary.data}
            <tfoot>
              <tr>
                <td colspan="3" title={tr("La suma de los enchufes. El consumo de toda la casa sale de la factura.")}>{ALL}</td>
                <td class="r">{join(kwh(summary.data.today.total.kwh))}</td>
                <td class="r">{moneyText(summary.data.today.total.cost)}</td>
                <td class="r">{join(kwh(summary.data.month.total.kwh))}</td>
                <td class="r">{moneyText(summary.data.month.total.cost)}</td>
                <td></td>
              </tr>
            </tfoot>
          {/if}
        </table>
      </div>
    {/if}
  </section>
{/if}

<style>
  .dev {
    width: 220px;
  }
  .tiles {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(200px, 1fr));
    gap: 12px;
    margin-bottom: 12px;
  }
  .chart-panel {
    margin-bottom: 12px;
  }
  .gap {
    margin-bottom: 10px;
  }
  .total {
    font-size: 12.5px;
  }
  .busy {
    opacity: 0.6;
    transition: opacity 0.15s;
  }
  .linklike {
    color: var(--text);
    font-weight: 550;
  }
  .linklike:hover {
    color: var(--accent);
    text-decoration: underline;
  }
  tr.selected td {
    background: var(--sel);
  }
  tr.selected td:first-child {
    box-shadow: inset 2px 0 0 var(--accent);
  }
  .share {
    display: flex;
    align-items: center;
    gap: 8px;
    min-width: 140px;
  }
  .bar {
    flex: 1;
    height: 6px;
    border-radius: 1px;
    background: var(--surface-3);
    overflow: hidden;
  }
  .bar span {
    display: block;
    height: 100%;
    border-radius: 1px;
    background: var(--s1);
  }
  .share .num {
    width: 40px;
    text-align: right;
    font-size: 12px;
  }
</style>

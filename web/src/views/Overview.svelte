<script lang="ts">
  // Resumen: lo que hay que mirar de un vistazo. Potencia ahora, plata de hoy y del mes,
  // la próxima factura y el tope del subsidio, hosts y apps con problemas.
  import { Server, LayoutGrid, ReceiptText, ChevronRight } from "@lucide/svelte";
  import PageHeader from "../components/PageHeader.svelte";
  import StatTile from "../components/StatTile.svelte";
  import TimeChart from "../components/TimeChart.svelte";
  import Meter from "../components/Meter.svelte";
  import Banner from "../components/Banner.svelte";
  import Empty from "../components/Empty.svelte";
  import StateBadge from "../components/StateBadge.svelte";
  import Sparkline from "../components/Sparkline.svelte";
  import { ApiError, get } from "../lib/api";
  import { has } from "../lib/app.svelte";
  import { resource } from "../lib/resource.svelte";
  import { power, hostsLive, seedHosts, watchHosts } from "../lib/live.svelte";
  import { tick } from "../lib/now.svelte";
  import { href } from "../lib/router.svelte";
  import { watts, kwh, money, moneyText, pctText, join, ago, toMs, isoDay, num, setCurrency } from "../lib/format";
  import { appStatus, appHasProblem, hostStatus, capLine, tempsText } from "../lib/status";
  import type { App, Bill, Forecast, HostSummary, PowerHistory, PowerSummary } from "../lib/types";

  const none = <T,>() => Promise.resolve(null as T | null);
  const notFound = <T,>(e: unknown): T | null => {
    if (e instanceof ApiError && e.status === 404) return null;
    throw e;
  };

  const summary = resource(() => (has("power") ? get<PowerSummary>("/api/power/summary") : none<PowerSummary>()), { every: 60_000 });
  const hist = resource(() => (has("power") ? get<PowerHistory>("/api/power/history?device=&range=24h") : none<PowerHistory>()), { every: 300_000 });
  // 404 = todavía no hay facturas: no es un error, es "sin estimación".
  const forecast = resource(() => (has("billing") ? get<Forecast>("/api/billing/forecast").catch(notFound<Forecast>) : none<Forecast>()), { every: 300_000 });
  const bills = resource(() => (has("billing") ? get<Bill[]>("/api/billing/bills") : none<Bill[]>()), { every: 600_000 });
  const hosts = resource(() => (has("hosts") ? get<HostSummary[]>("/api/hosts") : none<HostSummary[]>()), { every: 60_000 });
  const apps = resource(() => (has("apps") ? get<App[]>("/api/apps") : none<App[]>()), { every: 30_000 });

  $effect(() => {
    if (forecast.data?.currency) setCurrency(forecast.data.currency);
  });

  // Hosts en vivo mientras el resumen está abierto.
  $effect(() => {
    const list = hosts.data;
    if (!list) return;
    seedHosts(list);
    return watchHosts(list.map((h) => h.id));
  });

  const liveHosts = $derived((hosts.data ?? []).map((h) => hostsLive[h.id] ?? { host: h, metrics: h.metrics, ts: 0, cpu: [] }));
  const online = $derived(liveHosts.filter((s) => s.host.online).length);

  const shownApps = $derived((apps.data ?? []).filter((a) => !a.hidden));
  const badApps = $derived(shownApps.filter((a) => appHasProblem(a.state)));

  const powerStale = $derived(power.ts > 0 && tick.now - power.ts > 30_000 ? ago(power.ts, tick.now) : "");
  const pts = $derived(hist.data?.points ?? []);
  const avg24 = $derived.by(() => {
    const v = pts.map((p) => p.w);
    return v.length ? v.reduce((a, b) => a + b, 0) / v.length : null;
  });

  const fc = $derived(forecast.data);
  /** La última factura cargada: la base de la estimación, para comparar. */
  const lastBill = $derived(bills.data?.[0] ?? null);
  const fcDelta = $derived.by(() => {
    if (!fc || !lastBill?.total) return undefined;
    const d = (fc.lines.total / lastBill.total - 1) * 100;
    return { text: `${d >= 0 ? "+" : "−"}${pctText(Math.abs(d))} vs. la última`, tone: d > 2 ? ("bad" as const) : d < -2 ? ("good" as const) : ("neutral" as const) };
  });
  const capText = $derived.by(() => capLine(fc));
</script>

<PageHeader title="Resumen" sub="La casa ahora, la plata del mes y lo que necesita atención." />

<div class="tiles">
  {#if has("power")}
    <StatTile
      label="Potencia ahora"
      help="Suma de lo que miden los enchufes y los equipos sin enchufe, sin contar dos veces el mismo equipo."
      value={power.ready && power.devices.length ? watts(power.totalW) : null}
      loading={!power.ready && !powerStale}
      stale={powerStale}
      sub={power.ready && !power.devices.length ? "No hay enchufes configurados" : avg24 != null ? `Promedio 24 h: ${join(watts(avg24))}` : undefined}
      spark={pts.map((p) => p.w)}
      href={href("energia")}
    />
    <StatTile
      label="Hoy"
      help="Costo de lo consumido desde las 0 h, con el precio marginal de la última factura."
      value={summary.data ? money(summary.data.today.total.cost) : null}
      prefix
      big
      loading={summary.loading}
      sub={summary.data ? join(kwh(summary.data.today.total.kwh)) : undefined}
    />
    <StatTile
      label="Este mes"
      help="Desde el 1 del mes. La proyección supone que seguís consumiendo como hasta ahora."
      value={summary.data ? money(summary.data.month.total.cost) : null}
      prefix
      big
      loading={summary.loading}
      sub={summary.data ? `${join(kwh(summary.data.month.total.kwh))}${summary.data.forecast.cost != null ? ` · proyección medida ${moneyText(summary.data.forecast.cost)}` : ""}` : undefined}
    />
  {/if}
  {#if has("billing")}
    <StatTile
      label="Próxima factura"
      help="Estimación con la tarifa de la última factura cargada y el consumo proyectado al cierre del período."
      value={fc ? money(fc.lines.total) : null}
      prefix
      loading={forecast.loading}
      delta={fcDelta}
      sub={fc ? capText : forecast.error ? "Sin estimación" : forecast.loading ? undefined : "Sin facturas cargadas"}
      href={href("energia", "facturas")}
    />
  {/if}
</div>

{#if has("alerts")}
  <div class="row">{#await import("./alerts/AttentionCard.svelte") then { default: AttentionCard }}<AttentionCard />{/await}</div>
{/if}
{#if has("security")}
  <div class="row">{#await import("./security/OverviewCard.svelte") then { default: SecurityCard }}<SecurityCard />{/await}</div>
{/if}

{#if summary.error && !summary.data}
  <div class="gap"><Banner text="No se pudo cargar el consumo: {summary.error}" retry={summary.reload} /></div>
{/if}

<div class="row two">
  {#if has("power")}
    <section class="panel">
      <div class="panel-head">
        <h2>Potencia medida</h2>
        <span class="sub">últimas 24 h</span>
        <span class="grow"></span>
        <a class="btn sm ghost" href={href("energia")}>Ver Energía <ChevronRight size={14} /></a>
      </div>
      <div class="panel-body">
        {#if hist.loading}
          <span class="skeleton" style="height: 200px"></span>
        {:else if hist.error && !hist.data}
          <Banner text="No se pudo cargar la historia: {hist.error}" retry={hist.reload} />
        {:else if pts.length < 2}
          <Empty title="Todavía no hay historia" text="Aparece después de unos minutos midiendo. Revisá que haya enchufes configurados." action="Configurar enchufes" href={href("settings", "power")} />
        {:else}
          <TimeChart
            label="Potencia medida por los enchufes en las últimas 24 horas"
            x={pts.map((p) => toMs(p.t ?? 0))}
            ys={[pts.map((p) => p.w)]}
            series={[{ label: "Potencia", color: "--s1", fill: true }]}
            height={200}
            fmtY={(v) => num(v)}
            fmtTip={(v) => join(watts(v))}
            unit="W"
          />
        {/if}
      </div>
    </section>
  {/if}

  {#if has("billing")}
    <section class="panel">
      <div class="panel-head">
        <ReceiptText size={15} />
        <h2>Factura en curso</h2>
        <span class="grow"></span>
        <a class="btn sm ghost" href={href("energia", "facturas")}>Facturas <ChevronRight size={14} /></a>
      </div>
      <div class="panel-body bill">
        {#if forecast.loading}
          <span class="skeleton" style="height: 14px; width: 50%"></span>
          <span class="skeleton" style="height: 8px"></span>
          <span class="skeleton" style="height: 60px"></span>
        {:else if !fc}
          <Empty title="Sin estimación" text="Para estimar la próxima factura hace falta al menos una factura cargada." action="Cargar una factura" href={href("energia", "facturas")} />
        {:else}
          <p class="muted period">{isoDay(fc.from)} – {isoDay(fc.to)} · día {Math.floor(fc.elapsed_days)} de {fc.days}</p>
          <div class="cap">
            <div class="cap-row">
              <span>Consumido (estimado)</span>
              <span class="num">{join(kwh(fc.kwh_to_date))} {#if fc.subsidy.cap_kwh != null}<span class="meta">de {num(fc.subsidy.cap_kwh)} subsidiados</span>{/if}</span>
            </div>
            {#if fc.subsidy.cap_kwh != null}
              <Meter value={fc.kwh_to_date} max={Math.max(fc.subsidy.cap_kwh, fc.kwh_projected)} mark={fc.subsidy.cap_kwh} warn={2} crit={2} label="kWh consumidos contra el tope del subsidio" />
            {:else}
              <Meter value={fc.kwh_to_date} max={fc.kwh_projected || 1} label="kWh consumidos contra la proyección del período" />
            {/if}
            <p class="cap-note" class:over={fc.subsidy.passed}>{capText}.</p>
          </div>
          <dl class="kv">
            <dt>Proyección del período</dt>
            <dd class="num">{join(kwh(fc.kwh_projected))}</dd>
            <dt>Total estimado</dt>
            <dd class="num">{moneyText(fc.lines.total)}</dd>
            {#if lastBill}
              <dt>Última factura</dt>
              <dd class="num">{moneyText(lastBill.total)}</dd>
            {/if}
          </dl>
        {/if}
      </div>
    </section>
  {/if}
</div>

<div class="row two">
  {#if has("hosts")}
    <section class="panel">
      <div class="panel-head">
        <Server size={15} />
        <h2>Hosts</h2>
        {#if hosts.data}<span class="sub">{online} de {hosts.data.length} online</span>{/if}
        <span class="grow"></span>
        <a class="btn sm ghost" href={href("hosts")}>Ver todos <ChevronRight size={14} /></a>
      </div>
      {#if hosts.loading}
        <div class="panel-body"><span class="skeleton" style="height: 120px"></span></div>
      {:else if hosts.error && !hosts.data}
        <div class="panel-body"><Banner text="No se pudo cargar la lista de hosts: {hosts.error}" retry={hosts.reload} /></div>
      {:else if !liveHosts.length}
        <Empty title="No hay hosts" text="El server se mide solo; los demás aparecen al instalarles el agente." action="Agregar un host" href={href("settings", "hosts")} />
      {:else}
        <ul class="hosts">
          {#each liveHosts as s (s.host.id)}
            {@const st = hostStatus(s.host, tick.now)}
            <li>
              <a href={href("hosts", s.host.id)} class:stale={!s.host.online}>
                <span class="hname ellipsis">{s.host.name}</span>
                <StateBadge tone={st.tone} label={s.host.online ? "Online" : "Offline"} title={st.label} />
                <span class="num cell" title="CPU">{s.host.online ? pctText(s.host.cpu) : "—"}</span>
                <span class="num cell" title={s.host.metrics?.gpu ? "Temperatura de la CPU y de la GPU" : "Temperatura de la CPU"}>{s.host.online ? tempsText(s.host) : "—"}</span>
                <span class="num cell" title="Potencia">{s.host.online ? join(watts(s.host.power_w)) : "—"}</span>
                <span class="spark"><Sparkline values={s.cpu.map((p) => p.v)} min={0} max={100} label="CPU de {s.host.name}" /></span>
              </a>
            </li>
          {/each}
        </ul>
      {/if}
    </section>
  {/if}

  {#if has("apps")}
    <section class="panel">
      <div class="panel-head">
        <LayoutGrid size={15} />
        <h2>Apps</h2>
        {#if apps.data}<span class="sub">{badApps.length ? `${badApps.length} con problemas de ${shownApps.length}` : `${shownApps.length} running`}</span>{/if}
        <span class="grow"></span>
        <a class="btn sm ghost" href={href("apps")}>Ver todas <ChevronRight size={14} /></a>
      </div>
      {#if apps.loading}
        <div class="panel-body"><span class="skeleton" style="height: 120px"></span></div>
      {:else if apps.error && !apps.data}
        <div class="panel-body"><Banner text="No se pudo cargar la lista de apps: {apps.error}" retry={apps.reload} /></div>
      {:else if !badApps.length}
        <div class="panel-body ok-all">
          <StateBadge tone="ok" label="Todas las apps andan" />
        </div>
      {:else}
        <ul class="apps">
          {#each badApps as a (a.id)}
            {@const st = appStatus(a.state)}
            <li>
              <span class="aname ellipsis">{a.name}</span>
              <span class="meta ellipsis">{a.container ?? a.kind}</span>
              <StateBadge tone={st.tone} label={st.label} />
            </li>
          {/each}
        </ul>
      {/if}
    </section>
  {/if}
</div>

{#if has("home")}
  <div class="row two">{#await import("./home/OverviewCard.svelte") then { default: HomeCard }}<HomeCard />{/await}</div>
{/if}

<style>
  .tiles {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(220px, 1fr));
    gap: 12px;
    margin-bottom: 12px;
  }
  .gap {
    margin-bottom: 12px;
  }
  .row {
    display: grid;
    gap: 12px;
    margin-bottom: 12px;
  }
  .row.two {
    grid-template-columns: minmax(0, 1.7fr) minmax(300px, 1fr);
  }
  @media (max-width: 1000px) {
    .row.two {
      grid-template-columns: minmax(0, 1fr);
    }
  }
  .panel-head :global(svg) {
    color: var(--text-2);
  }
  .bill {
    display: flex;
    flex-direction: column;
    gap: 14px;
  }
  .period {
    font-size: 12.5px;
  }
  .cap {
    display: flex;
    flex-direction: column;
    gap: 7px;
  }
  .cap-row {
    display: flex;
    justify-content: space-between;
    gap: 8px;
    font-size: 13px;
  }
  .cap-note {
    font-size: 12.5px;
    color: var(--text-2);
  }
  .cap-note.over {
    color: var(--warn);
  }
  .kv {
    display: grid;
    grid-template-columns: 1fr auto;
    gap: 6px 12px;
    margin: 0;
    font-size: 13px;
  }
  .kv dt {
    color: var(--text-2);
  }
  .kv dd {
    margin: 0;
    text-align: right;
  }
  ul {
    list-style: none;
    margin: 0;
    padding: 4px 0;
  }
  .hosts a {
    display: grid;
    grid-template-columns: minmax(80px, 1fr) 110px 52px 140px 64px minmax(60px, 120px);
    align-items: center;
    gap: 10px;
    padding: 7px 14px;
    color: var(--text);
    text-decoration: none;
  }
  .hosts a:hover {
    background: var(--hover);
    text-decoration: none;
  }
  .hname {
    font-weight: 550;
  }
  .cell {
    text-align: right;
    font-size: 12.5px;
    white-space: nowrap;
  }
  .apps li {
    display: grid;
    grid-template-columns: minmax(80px, 1fr) minmax(0, 1fr) auto;
    gap: 10px;
    align-items: center;
    padding: 7px 14px;
  }
  .ok-all {
    display: flex;
    align-items: center;
    min-height: 80px;
  }
  @media (max-width: 640px) {
    .hosts a {
      grid-template-columns: 1fr auto 52px;
    }
    .hosts a > :nth-child(4),
    .hosts a > :nth-child(5),
    .hosts .spark {
      display: none;
    }
  }
</style>

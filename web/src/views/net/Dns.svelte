<script lang="ts">
  // DNS: lo que registra AdGuard Home. Toda la red: totales, consultas por hora de las últimas
  // 24 h y los top salen de las estadísticas de AdGuard (los mismos números que el tile de
  // arriba). Un equipo: lo que Sentinel leyó del registro de AdGuard (por hora y sus últimas
  // consultas). Si algo cubre menos de 24 h, lo dice ("desde las 11:27").
  import Banner from "../../components/Banner.svelte";
  import StatTile from "../../components/StatTile.svelte";
  import Select from "../../components/Select.svelte";
  import TimeChart from "../../components/TimeChart.svelte";
  import BarList from "./BarList.svelte";
  import QueryTable from "./QueryTable.svelte";
  import { get } from "../../lib/api";
  import { resource } from "../../lib/resource.svelte";
  import { hourMin, num } from "../../lib/format";
  import { hourly } from "../../lib/net";
  import type { NetAdGuardInfo, NetDNSReport, NetDevice } from "../../lib/types";
  import { tr } from "../../lib/i18n";

  let { devices, adguard, onopen }: { devices: Map<string, NetDevice>; adguard?: NetAdGuardInfo; onopen: (id: string) => void } = $props();

  let device = $state("");
  const rep = resource(() => get<NetDNSReport>(`/api/net/dns${device ? `?device=${encodeURIComponent(device)}` : ""}`), { every: 60_000 });
  const r = $derived(rep.data);

  const options = $derived([
    { value: "", label: tr("Toda la red") },
    ...[...devices.values()]
      .filter((d) => d.net === "lan")
      .sort((a, b) => (b.dns?.queries ?? 0) - (a.dns?.queries ?? 0) || a.name.localeCompare(b.name, "es"))
      .map((d) => ({ value: d.id, label: d.name, hint: d.dns ? tr("{0} en 24 h", num(d.dns.queries)) : d.ip })),
  ]);

  const series = $derived(hourly(r?.hours ?? []));
  const pct = (b: number, q: number) => (q ? tr("{0} % bloqueadas", num((b / q) * 100, 1)) : "");
  const ag = $derived(r?.adguard ?? adguard);
  const span = $derived(r?.from ? tr("desde las {0}", hourMin(r.from)) : tr("últimas 24 h"));
  const srcText = $derived(r?.hours_from === "adguard" ? tr("estadísticas de AdGuard") : tr("registro leído por Sentinel"));
</script>

<div class="bar">
  <div class="sel"><Select bind:value={device} {options} label="Device" /></div>
  {#if ag?.version}<span class="meta">AdGuard Home {ag.version}</span>{/if}
</div>

{#if ag?.state === "auth_invalid"}
  <div class="gap"><Banner text={tr("AdGuard rechazó el usuario o la clave: revisalos en Settings → Red.")} retry={rep.reload} /></div>
{:else if ag?.state === "error"}
  <div class="gap"><Banner text={tr("Sin conexión con AdGuard Home: {0}.", ag.error ?? tr("error desconocido"))} retry={rep.reload} /></div>
{/if}
{#if rep.error && !r}
  <Banner text={tr("No se pudo leer el DNS: {0}", rep.error)} retry={rep.reload} />
{:else if r?.error}
  <div class="gap"><Banner tone="warn" text={r.error} /></div>
{/if}

<div class="tiles">
  <StatTile label={tr("Consultas")} help={device ? tr("Consultas de este equipo en las últimas 24 horas, sumadas por Sentinel al leer el registro de AdGuard (si empezó a leerlo hace menos, dice desde cuándo).") : tr("Consultas de toda la red en las últimas 24 horas según las estadísticas de AdGuard Home (las mismas del tile de Red).")} value={r ? { v: num(r.queries), u: "" } : null} loading={rep.loading} sub={r ? span : undefined} />
  <StatTile label={tr("Bloqueadas")} help={tr("Consultas que AdGuard no respondió con lo pedido por una lista de bloqueo, navegación segura, control parental o servicio bloqueado.")} value={r ? { v: num(r.blocked), u: "" } : null} loading={rep.loading} sub={r ? pct(r.blocked, r.queries) : undefined} />
</div>

<section class="panel gap">
  <div class="panel-head"><h2>{tr("Consultas por hora")}</h2><span class="sub">{span}{device ? ` · ${devices.get(device)?.name ?? ""}` : tr(" · toda la red")}{r ? ` · ${srcText}` : ""}</span></div>
  <div class="panel-body">
    {#if r && r.hours.length}
      <TimeChart label={tr("Consultas DNS por hora")} kind="bars" x={series.x} ys={[series.y]} series={[{ label: tr("Consultas"), color: "--s1" }]} height={170} fmtY={(v) => num(v)} fmtTip={(v) => tr("{0} consultas", num(v))} fmtX={(ms) => hourMin(ms)} />
    {:else if r}
      <p class="meta">{tr("Todavía no hay consultas guardadas: Sentinel lee el registro de AdGuard cada minuto (Settings → Red → Leer el registro de DNS cada).")}</p>
    {:else}
      <span class="skeleton" style="height: 170px"></span>
    {/if}
  </div>
</section>

<div class="cols gap">
  <section class="panel">
    <div class="panel-head"><h2>{tr("Dominios más pedidos")}</h2>{#if r?.period}<span class="sub">{r.period}</span>{/if}</div>
    <div class="panel-body"><BarList label={tr("Dominios más pedidos")} items={(r?.top_domains ?? []).map((d) => ({ label: d.domain, n: d.n }))} empty={tr("Sin consultas.")} /></div>
  </section>
  <section class="panel">
    <div class="panel-head"><h2>{tr("Más bloqueados")}</h2>{#if r?.period}<span class="sub">{r.period}</span>{/if}</div>
    <div class="panel-body"><BarList label={tr("Dominios más bloqueados")} items={(r?.top_blocked ?? []).map((d) => ({ label: d.domain, n: d.n }))} empty={tr("Nada bloqueado.")} /></div>
  </section>
  {#if !device}
    <section class="panel">
      <div class="panel-head"><h2>{tr("Equipos que más consultan")}</h2>{#if r?.period}<span class="sub">{r.period}</span>{/if}</div>
      <div class="panel-body">
        <BarList
          label={tr("Equipos que más consultan")}
          items={(r?.top_clients ?? []).map((c) => ({ label: c.name || c.ip, n: c.n, title: `${c.name ?? ""} ${c.ip}: ${num(c.n)}`, onclick: c.device_id ? () => onopen(c.device_id!) : () => (device = "") }))}
          empty={tr("Sin datos de clientes.")}
        />
      </div>
    </section>
  {/if}
</div>

<section class="panel">
  <div class="panel-head"><h2>{tr("Últimas consultas")}</h2>{#if r}<span class="sub num">{num(r.recent.length)}</span>{/if}</div>
  {#if r?.recent.length}
    <QueryTable queries={r.recent} {devices} showClient={!device} {onopen} />
  {:else if r}
    <div class="panel-body"><p class="meta">{tr("Sin consultas{0}", device ? tr(" de este equipo. Puede que use otro DNS.") : ".")}</p></div>
  {/if}
</section>

<style>
  .bar {
    display: flex;
    align-items: center;
    gap: 12px;
    margin-bottom: 12px;
  }
  .sel {
    width: 280px;
  }
  .gap {
    margin-bottom: 12px;
  }
  .tiles {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(200px, 1fr));
    gap: 12px;
    margin-bottom: 12px;
  }
  .cols {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(300px, 1fr));
    gap: 12px;
  }
  @media (max-width: 760px) {
    .sel {
      width: 100%;
    }
  }
</style>

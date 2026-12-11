<script lang="ts">
  // Detalle de una entidad en un panel lateral: valor en vivo (home.entity.<id>, con
  // atributos), de dónde sale, la historia de 24 h o 7 d y todos los atributos.
  // Numérica: línea con el promedio de cada tramo. No numérica: franja con los estados y la
  // lista de cambios (que es también la vista en tabla).
  import Drawer from "../../components/Drawer.svelte";
  import Banner from "../../components/Banner.svelte";
  import Seg from "../../components/Seg.svelte";
  import StateBadge from "../../components/StateBadge.svelte";
  import TimeChart from "../../components/TimeChart.svelte";
  import { get } from "../../lib/api";
  import { resource } from "../../lib/resource.svelte";
  import { subscribe } from "../../lib/stream.svelte";
  import { tick } from "../../lib/now.svelte";
  import { ago, clock, day, hourMin, join, num } from "../../lib/format";
  import { activeState, entityIcon, entityValue, noData, stateLabel } from "../../lib/home";
  import type { HomeEntity, HomeEntityDetail } from "../../lib/types";
  import { tr } from "../../lib/i18n";

  let { id, base, deviceName, areaName, integrationName, onclose }: {
    id: string;
    /** lo que ya se sabe de la lista (se ve enseguida, antes de que llegue el detalle) */
    base?: HomeEntity;
    deviceName?: string;
    areaName?: string;
    integrationName?: string;
    onclose: () => void;
  } = $props();

  let range = $state<"24h" | "7d">("24h");
  const detail = resource(() => get<HomeEntityDetail>(`/api/home/entity/${encodeURIComponent(id)}?range=${range}`));
  let live = $state<HomeEntity | null>(null);
  $effect(() => subscribe<HomeEntity>(`home.entity.${id}`, (e) => (live = e)));

  const e = $derived(live ?? detail.data?.entity ?? base ?? null);
  const hist = $derived(detail.data?.history ?? null);
  const value = $derived(e ? entityValue(e) : { v: "—", u: "" });
  const Icon = $derived(e ? entityIcon(e) : null);
  const tone = $derived(!e ? "off" : e.state === "unavailable" ? "crit" : e.state === "unknown" ? "warn" : activeState(e.state) ? "ok" : "off");

  const pts = $derived(hist?.points ?? []);
  const yMin = $derived.by(() => {
    if (!pts.length) return 0;
    const lo = Math.min(...pts.map((p) => p.v));
    const hi = Math.max(...pts.map((p) => p.v));
    if (lo >= 0 && lo < (hi - lo) * 0.6) return 0;
    return lo - Math.max((hi - lo) * 0.15, Math.abs(lo) * 0.02, 0.5);
  });
  const stats = $derived.by(() => {
    if (!pts.length) return null;
    return { min: Math.min(...pts.map((p) => p.lo)), max: Math.max(...pts.map((p) => p.hi)), avg: pts.reduce((a, p) => a + p.v, 0) / pts.length };
  });
  // Huecos: donde falta más de un tramo y medio, un null corta la línea (no se inventan datos).
  const series = $derived.by(() => {
    const x: number[] = [];
    const y: (number | null)[] = [];
    const gap = (hist?.step ?? 300) * 1000 * 1.5;
    for (let i = 0; i < pts.length; i++) {
      if (i > 0 && pts[i].t - pts[i - 1].t > gap) {
        x.push(pts[i - 1].t + 1);
        y.push(null);
      }
      x.push(pts[i].t);
      y.push(pts[i].v);
    }
    return { x, y };
  });
  const fmtV = (v: number) => (Math.abs(v) >= 100 ? num(v) : num(v, Math.abs(v) >= 10 ? 1 : 2));
  const unit = $derived(e?.unit ?? "");

  // Franja de estados: cada tramo con su ancho proporcional al tiempo.
  const spans = $derived.by(() => {
    const s = hist?.states ?? [];
    if (!s.length) return [];
    const end = Date.now();
    const start = end - (range === "24h" ? 86400_000 : 7 * 86400_000);
    return s
      .map((x, i) => {
        const from = Math.max(x.t, start);
        const to = i + 1 < s.length ? s[i + 1].t : end;
        return { s: x.s, from, to, w: ((to - from) / (end - start)) * 100 };
      })
      .filter((x) => x.w > 0);
  });
  const when = (t: number) => (range === "24h" ? hourMin(t) : `${day(t)} ${hourMin(t)}`);
  const changes = $derived([...(hist?.states ?? [])].reverse().slice(0, 50));

  const attrs = $derived(Object.entries(e?.attributes ?? detail.data?.entity.attributes ?? {}).sort(([a], [b]) => a.localeCompare(b)));
  const attrText = (v: unknown) => (v == null ? "—" : typeof v === "object" ? JSON.stringify(v) : String(v));
  const title = $derived(e?.name ?? id);
</script>

<Drawer {title} {onclose} width={560}>
  {#if e}
    <div class="head">
      {#if Icon}<span class="ic" class:on={activeState(e.state)}><Icon size={20} /></span>{/if}
      <div class="val" class:num={e.num != null}>
        <span class="v">{value.v}</span>{#if value.u}<span class="unit">{value.u}</span>{/if}
      </div>
      {#if noData(e.state)}<StateBadge tone={tone} label={stateLabel(e)} />{/if}
    </div>
    <p class="meta when">{tr("Cambió {0} · actualizado {1}", ago(e.last_changed, tick.now), ago(e.last_updated, tick.now))}</p>

    <dl class="kv">
      <dt>{tr("Entidad")}</dt>
      <dd class="mono ellipsis">{e.id}</dd>
      {#if integrationName}<dt>{tr("Integración")}</dt><dd>{integrationName}</dd>{/if}
      {#if deviceName}<dt>{tr("Dispositivo")}</dt><dd>{deviceName}{#if detail.data?.device?.model}<span class="meta dev-model">{[detail.data.device.manufacturer, detail.data.device.model].filter(Boolean).join(" · ")}</span>{/if}</dd>{/if}
      {#if areaName}<dt>{tr("Área")}</dt><dd>{areaName}</dd>{/if}
      {#if e.device_class}<dt>{tr("Tipo")}</dt><dd class="mono">{e.device_class}</dd>{/if}
      {#if e.category}<dt>{tr("Categoría")}</dt><dd>{e.category === "diagnostic" ? tr("Diagnóstico") : tr("Configuración")}</dd>{/if}
      <dt>{tr("Historia")}</dt>
      <dd>{e.tracked ? tr("Sentinel la guarda por minuto y por hora") : tr("Se le pide a Home Assistant al abrir este panel")}</dd>
    </dl>
  {/if}

  <section class="hist">
    <div class="hist-head">
      <h3>{hist?.numeric ? tr("Valor{0}", unit ? ` (${unit})` : "") : tr("Estados")}</h3>
      <span class="meta">{hist?.source === "sentinel" ? tr("historia de Sentinel") : hist?.source === "ha" ? tr("historia de Home Assistant") : ""}</span>
      <span class="grow"></span>
      <Seg bind:value={range} label={tr("Rango de la historia")} options={[{ value: "24h", label: "24 h" }, { value: "7d", label: "7 d" }]} />
    </div>
    {#if detail.loading}
      <span class="skeleton" style="height: 180px"></span>
    {:else if detail.error && !detail.data}
      <Banner text={tr("No se pudo cargar el detalle: {0}", detail.error)} retry={detail.reload} />
    {:else if hist?.error && !pts.length && !spans.length}
      <Banner tone="warn" text={hist.error} />
    {:else if hist?.numeric}
      {#if pts.length < 2}
        <p class="muted small">{tr("Todavía no hay historia para este rango.")}</p>
      {:else}
        <TimeChart
          label={tr("{0}: promedio cada {1} en {2}", title, hist.step >= 3600 ? tr("hora") : tr("{0} minutos", hist.step / 60), range === '24h' ? tr("las últimas 24 horas") : tr("los últimos 7 días"))}
          x={series.x}
          ys={[series.y]}
          series={[{ label: tr("Promedio"), color: "--s1", fill: true }]}
          height={190}
          yMin={yMin}
          fmtY={(v) => fmtV(v)}
          fmtTip={(v) => join({ v: fmtV(v), u: unit })}
          fmtX={(t) => (range === "24h" ? clock(t) : `${day(t)} ${hourMin(t)}`)}
          unit={unit || undefined}
        />
        {#if stats}
          <p class="meta stats num">{tr("Mínimo {0} · promedio {1} · máximo {2} {3}", fmtV(stats.min), fmtV(stats.avg), fmtV(stats.max), unit)}</p>
        {/if}
      {/if}
    {:else if spans.length}
      <div class="strip" role="img" aria-label={tr("Estados de {0} en {1}", title, range === '24h' ? tr("las últimas 24 horas") : tr("los últimos 7 días"))}>
        {#each spans as s, i (i)}
          <span
            class="seg"
            class:on={activeState(s.s)}
            class:bad={noData(s.s)}
            style="width: {s.w}%"
            title="{stateLabel({ domain: e?.domain ?? '', device_class: e?.device_class, state: s.s })}: {when(s.from)} – {when(s.to)}"
          ></span>
        {/each}
      </div>
      <div class="strip-axis meta"><span>{range === "24h" ? tr("hace 24 h") : tr("hace 7 días")}</span><span>{tr("ahora")}</span></div>
      <div class="legend meta">
        <span><i class="sw on"></i>{tr("Prendido, abierto o activo")}</span>
        <span><i class="sw"></i>{tr("Apagado o cerrado")}</span>
        <span><i class="sw bad"></i>{tr("Sin dato")}</span>
      </div>
      <div class="table-wrap changes">
        <table class="data">
          <thead><tr><th>{tr("Desde")}</th><th>{tr("Estado")}</th></tr></thead>
          <tbody>
            {#each changes as c, i (i)}
              <tr><td class="num">{when(c.t)}</td><td>{stateLabel({ domain: e?.domain ?? "", device_class: e?.device_class, state: c.s })}</td></tr>
            {/each}
          </tbody>
        </table>
      </div>
    {:else}
      <p class="muted small">{tr("Sin cambios en este rango.")}</p>
    {/if}
  </section>

  {#if attrs.length}
    <section>
      <h3 class="section-label">{tr("Atributos")}</h3>
      <dl class="kv attrs">
        {#each attrs as [k, v] (k)}
          <dt class="mono">{k}</dt>
          <dd class="mono">{attrText(v)}</dd>
        {/each}
      </dl>
    </section>
  {/if}
</Drawer>

<style>
  .head {
    display: flex;
    align-items: center;
    gap: 12px;
  }
  .ic {
    display: grid;
    place-items: center;
    width: 38px;
    height: 38px;
    border-radius: 50%;
    border: 1px solid var(--line-strong);
    color: var(--text-2);
    flex: none;
  }
  .ic.on {
    color: var(--accent);
  }
  .val {
    display: flex;
    align-items: baseline;
    font-size: 22px;
  }
  .val.num {
    font-size: 26px;
    font-weight: 500;
    letter-spacing: -0.02em;
  }
  .val .unit {
    font-size: 14px;
    margin-left: 5px;
    letter-spacing: 0;
  }
  .when {
    margin-top: -6px;
  }
  .kv {
    display: grid;
    grid-template-columns: max-content minmax(0, 1fr);
    gap: 6px 14px;
    margin: 0;
    font-size: 13px;
  }
  .kv dt {
    color: var(--text-2);
  }
  .kv dd {
    margin: 0;
    min-width: 0;
    overflow-wrap: anywhere;
  }
  .dev-model {
    margin-left: 8px;
  }
  .attrs {
    font-size: 12px;
  }
  .hist {
    display: flex;
    flex-direction: column;
    gap: 8px;
    padding-top: 12px;
    border-top: 1px solid var(--line);
  }
  .hist-head {
    display: flex;
    align-items: center;
    gap: 8px;
  }
  .hist-head h3 {
    font-size: 13px;
    font-weight: 600;
  }
  .grow {
    flex: 1;
  }
  .small {
    font-size: 12.5px;
  }
  .stats {
    font-size: 12px;
  }
  .strip {
    display: flex;
    gap: 2px;
    height: 22px;
  }
  .seg {
    min-width: 2px;
    border-radius: 4px;
    background: var(--surface-3);
  }
  .seg.on {
    background: var(--s1);
  }
  .seg.bad {
    background: repeating-linear-gradient(135deg, var(--surface-3) 0 3px, var(--line-strong) 3px 6px);
  }
  .strip-axis {
    display: flex;
    justify-content: space-between;
    font-size: 11px;
  }
  .legend {
    display: flex;
    flex-wrap: wrap;
    gap: 4px 14px;
    font-size: 11.5px;
  }
  .sw {
    display: inline-block;
    width: 10px;
    height: 10px;
    border-radius: 3px;
    margin-right: 5px;
    vertical-align: -1px;
    background: var(--surface-3);
    border: 1px solid var(--line-strong);
  }
  .sw.on {
    background: var(--s1);
    border-color: transparent;
  }
  .sw.bad {
    background: repeating-linear-gradient(135deg, var(--surface-3) 0 2px, var(--line-strong) 2px 4px);
  }
  .changes {
    max-height: 220px;
    border: 1px solid var(--line);
    border-radius: var(--radius-sm);
  }
  .section-label {
    margin-bottom: 8px;
  }
</style>

<script lang="ts">
  // Alertas: las abiertas arriba (severity, desde cuándo, valor contra umbral, link al
  // recurso, mute y ack) y el historial con filtros. La pestaña Reglas edita las
  // reglas (views/alerts/Rules.svelte).
  import { Bell, BellOff, Check, ChevronRight, History, Search, Undo2 } from "@lucide/svelte";
  import PageHeader from "../components/PageHeader.svelte";
  import Section from "../components/Section.svelte";
  import Seg from "../components/Seg.svelte";
  import Select from "../components/Select.svelte";
  import Banner from "../components/Banner.svelte";
  import Empty from "../components/Empty.svelte";
  import StateBadge from "../components/StateBadge.svelte";
  import Rules from "./alerts/Rules.svelte";
  import { get, post, errText } from "../lib/api";
  import { alerts, SEV_LABEL, SEV_TONE, stateLabel, alertHref, normalizeLegacy } from "../lib/alerts.svelte";
  import { tick } from "../lib/now.svelte";
  import { href } from "../lib/router.svelte";
  import { toast } from "../lib/toast.svelte";
  import { ago, clock, day, duration } from "../lib/format";
  import type { Alert, AlertHistory, AlertRules, Severity } from "../lib/types";
  import { tr, locale } from "../lib/i18n";

  let { tab }: { tab?: string } = $props();
  const view = $derived(tab === "reglas" ? "reglas" : "alertas");

  const list = $derived(alerts.data.alerts);

  // ---------- acciones ----------
  let busy = $state<Record<number, boolean>>({});

  const SILENCE = [
    { value: "60", label: "1 hora" },
    { value: "480", label: "8 horas" },
    { value: "1440", label: "24 horas" },
    { value: "resolve", label: tr("Hasta que se resuelva") },
  ];

  async function silence(a: Alert, v: string) {
    busy[a.id] = true;
    try {
      const body = v === "off" ? { minutes: 0 } : v === "resolve" ? { until_resolved: true } : { minutes: Number(v) };
      await post(`/api/alerts/${a.id}/silence`, body);
      toast(v === "off" ? tr("Mute quitado: vuelve a avisar") : tr("Alerta en mute"));
      reloadHistory();
    } catch (e) {
      toast(errText(e), "crit", 5000);
    } finally {
      busy[a.id] = false;
    }
  }

  async function ack(a: Alert, on: boolean) {
    busy[a.id] = true;
    try {
      await post(`/api/alerts/${a.id}/ack`, { ack: on });
      toast(on ? tr("Ack: no vuelve a avisar mientras siga abierta") : tr("Ack quitado"));
      reloadHistory();
    } catch (e) {
      toast(errText(e), "crit", 5000);
    } finally {
      busy[a.id] = false;
    }
  }

  // ---------- historial ----------
  let sev = $state<"" | Severity>("");
  let stateF = $state<"" | "open" | "resolved">("");
  let rule = $state("");
  let q = $state("");
  let qApplied = $state("");
  let items = $state<Alert[]>([]);
  let next = $state<number | null>(null);
  let hLoading = $state(true);
  let hError = $state("");
  let hMore = $state(false);
  let rulesDoc = $state<AlertRules | null>(null);

  get<AlertRules>("/api/alerts/rules")
    .then((d) => (rulesDoc = d))
    .catch(() => {});
  const ruleOpts = $derived([{ value: "", label: tr("Todas las reglas") }, ...(rulesDoc?.rules ?? []).map((r) => ({ value: r.id, label: r.title }))]);

  function qs(before?: number) {
    const p = new URLSearchParams({ limit: "50" });
    if (sev) p.set("severity", sev);
    if (stateF) p.set("state", stateF);
    if (rule) p.set("rule", rule);
    if (qApplied) p.set("q", qApplied);
    if (before) p.set("before", String(before));
    return p.toString();
  }

  let seq = 0;
  async function loadHistory() {
    const my = ++seq;
    hError = "";
    try {
      const d = await get<AlertHistory>(`/api/alerts/history?${qs()}`);
      if (my !== seq) return;
      items = d.items.map(normalizeLegacy);
      next = d.next;
    } catch (e) {
      if (my === seq) hError = errText(e);
    } finally {
      if (my === seq) hLoading = false;
    }
  }
  const reloadHistory = () => loadHistory();

  async function more() {
    if (next == null) return;
    hMore = true;
    try {
      const d = await get<AlertHistory>(`/api/alerts/history?${qs(next)}`);
      items = [...items, ...d.items.map(normalizeLegacy)];
      next = d.next;
    } catch (e) {
      hError = errText(e);
    } finally {
      hMore = false;
    }
  }

  // Recarga al cambiar un filtro y cuando cambian las abiertas (una que se abre o se resuelve).
  $effect(() => {
    void [sev, stateF, rule, qApplied, view];
    if (view === "alertas") loadHistory();
  });
  let lastSig = "";
  $effect(() => {
    const sig = list.map((a) => a.id + a.state).join(",");
    if (lastSig && sig !== lastSig && view === "alertas") loadHistory();
    lastSig = sig;
  });

  /** "13:22" o "13:22 del 9 dic" si fue hace más de 20 h (para el tooltip de "Desde"). */
  const since = (a: Alert) => `${clock(a.started).slice(0, 5)}${Date.now() - a.started > 20 * 3600_000 ? tr(" del ") + day(a.started) : ""}`;
</script>

<PageHeader title={tr("Alertas")} sub={tr("Lo que necesita atención ahora, lo que pasó y las reglas que lo deciden.")}>
  <Seg
    label={tr("Vista")}
    value={view}
    options={[
      { value: "alertas", label: tr("Alertas") },
      { value: "reglas", label: tr("Reglas") },
    ]}
    onchange={(v) => (location.hash = v === "reglas" ? href("alertas", "reglas") : href("alertas"))}
  />
</PageHeader>

{#if view === "reglas"}
  <Rules />
{:else}
  {#snippet channelsLink()}
    <a class="btn sm ghost" href={href("settings", "alerts")}>{tr("Canales de aviso")} <ChevronRight size={14} /></a>
  {/snippet}
  <div class="stack">
  <Section
    title={tr("Abiertas")}
    icon={Bell}
    sub={alerts.ready ? (alerts.data.total ? `${alerts.data.total} ${alerts.data.total === 1 ? tr("abierta") : tr("abiertas")}` : tr("ninguna")) : ""}
    actions={channelsLink}
    flush
  >
    {#if !alerts.ready}
      <div class="panel-body"><span class="skeleton" style="height: 80px"></span></div>
    {:else if !list.length}
      <div class="panel-body ok-all"><StateBadge tone="ok" label={tr("No hay alertas abiertas")} /></div>
    {:else}
      <div class="table-wrap">
        <table class="data active">
          <thead>
            <tr><th class="fit">Severity</th><th>{tr("Alerta")}</th><th class="fit">{tr("Ahora")}</th><th class="fit">{tr("Umbral")}</th><th class="fit">{tr("Desde")}</th><th class="fit">{tr("Estado")}</th><th class="fit"><span class="sr-only">{tr("Acciones")}</span></th></tr>
          </thead>
          <tbody>
            {#each list as a (a.id)}
              <tr class:dim={a.state !== "firing"}>
                <td><StateBadge tone={SEV_TONE[a.severity]} label={SEV_LABEL[a.severity]} /></td>
                <td class="title wrap">
                  <a href={alertHref(a)} title={tr("Ir a {0}", a.title)}>{a.title}</a>{#if a.rule_name !== a.title}<span class="meta"> · {a.rule_name}</span>{/if}
                </td>
                <td class="num val" title={a.text || undefined}>{a.text || "—"}</td>
                <td class="num muted val" title={a.limit || undefined}>{a.limit || "—"}</td>
                <td class="num nowrap" title={tr("Desde las {0}", since(a))}>{ago(a.started, tick.now)}</td>
                <td>
                  {#if a.state === "firing"}<span class="chip {a.severity === 'info' ? 'info' : a.severity}">Firing</span>
                  {:else if a.state === "silenced"}<span class="chip" title={stateLabel(a)}><BellOff size={12} /> {stateLabel(a)}</span>
                  {:else}<span class="chip"><Check size={12} /> Acked</span>{/if}
                </td>
                <td class="actions">
                  {#if a.state === "silenced"}
                    <button class="btn sm" disabled={busy[a.id]} onclick={() => silence(a, "off")} title={tr("Que vuelva a avisar")}><Undo2 size={13} /> Unmute</button>
                  {:else}
                    <div class="sil">
                      <Select action value={""} options={SILENCE} placeholder="Mute…" label={tr("Mute de {0}", a.title)} disabled={busy[a.id]} onchange={(v) => silence(a, v)} />
                    </div>
                  {/if}
                  {#if a.acked_at}
                    <button class="btn sm ghost" disabled={busy[a.id]} onclick={() => ack(a, false)} title="Ack {ago(a.acked_at, tick.now)}">Unack</button>
                  {:else}
                    <button class="btn sm" disabled={busy[a.id]} onclick={() => ack(a, true)} title={tr("Ya lo sé: que no avise más mientras siga abierta")}><Check size={13} /> Ack</button>
                  {/if}
                </td>
              </tr>
            {/each}
          </tbody>
        </table>
      </div>
    {/if}
  </Section>

  <Section title={tr("Historial")} icon={History} sub={items.length ? `${items.length}${next != null ? "+" : ""}` : ""} flush>
    <div class="filters">
      <Seg
        label="Severity"
        bind:value={sev}
        options={[
          { value: "", label: tr("Todas") },
          { value: "warn", label: tr("Warn y critical") },
          { value: "crit", label: "Critical" },
        ]}
      />
      <Seg
        label={tr("Estado")}
        bind:value={stateF}
        options={[
          { value: "", label: tr("Todas") },
          { value: "open", label: tr("Abiertas") },
          { value: "resolved", label: "Resolved" },
        ]}
      />
      <div class="rule-sel"><Select compact bind:value={rule} options={ruleOpts} label={tr("Regla")} /></div>
      <form class="inbox search" onsubmit={(e) => (e.preventDefault(), (qApplied = q.trim()))}>
        <Search size={14} />
        <input bind:value={q} placeholder={tr("Buscar por título o recurso")} aria-label={tr("Buscar en el historial")} onblur={() => (qApplied = q.trim())} />
      </form>
    </div>
    {#if hLoading}
      <div class="panel-body"><span class="skeleton" style="height: 120px"></span></div>
    {:else if hError && !items.length}
      <div class="panel-body"><Banner text={tr("No se pudo cargar el historial: {0}", hError)} retry={reloadHistory} /></div>
    {:else if !items.length}
      <Empty title={tr("Nada en el historial")} text={sev || stateF || rule || qApplied ? tr("Ninguna alerta coincide con los filtros.") : tr("Cuando una regla dispare, va a quedar anotada acá.")} />
    {:else}
      <div class="table-wrap">
        <table class="data">
          <thead><tr><th>Severity</th><th>{tr("Alerta")}</th><th>{tr("Valor")}</th><th>{tr("Empezó")}</th><th class="r">{tr("Duró")}</th><th>{tr("Estado")}</th></tr></thead>
          <tbody>
            {#each items as a (a.id)}
              <tr>
                <td><StateBadge tone={SEV_TONE[a.severity]} label={SEV_LABEL[a.severity]} /></td>
                <td class="title wrap"><a href={alertHref(a)} title={tr("Ir a {0}", a.title)}>{a.title}</a>{#if a.rule_name !== a.title}<span class="meta"> · {a.rule_name}</span>{/if}</td>
                <td class="num">{a.text}{#if a.limit}<span class="meta"> · {a.limit}</span>{/if}</td>
                <td class="num" title={new Date(a.started).toLocaleString(locale)}>{day(a.started)} {clock(a.started).slice(0, 5)}</td>
                <td class="r num">{a.ended ? duration((a.ended - a.started) / 1000) : duration((tick.now - a.started) / 1000)}</td>
                <td>
                  {#if a.state === "resolved"}<StateBadge tone="ok" label="Resolved" />
                  {:else}<StateBadge tone={a.state === "firing" ? SEV_TONE[a.severity] : "off"} label={stateLabel(a)} />{/if}
                </td>
              </tr>
            {/each}
          </tbody>
        </table>
      </div>
      {#if hError}<div class="panel-body"><Banner text={hError} retry={reloadHistory} /></div>{/if}
      {#if next != null}
        <div class="more"><button class="btn sm" onclick={more} disabled={hMore}>{hMore ? tr("Cargando…") : tr("Cargar más")}</button></div>
      {/if}
    {/if}
  </Section>
  </div>
{/if}

<style>
  .stack {
    display: grid;
    gap: 12px;
  }
  .ok-all {
    display: flex;
    align-items: center;
    min-height: 64px;
  }
  /* La alerta se lee entera (con wrap si no entra); las columnas de valores, lo justo. */
  table.data td.title.wrap {
    white-space: normal;
    overflow-wrap: anywhere;
    min-width: 26ch;
    width: 100%;
  }
  table.data th.fit {
    width: 1%;
    white-space: nowrap;
  }
  .val {
    max-width: 22ch;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .nowrap {
    white-space: nowrap;
  }
  .title a {
    color: var(--text);
    font-weight: 600;
  }
  .title a:hover {
    text-decoration: underline;
  }
  .title .meta {
    color: var(--text-3);
  }
  tr.dim td:not(.actions) {
    opacity: 0.72;
  }
  .chip :global(svg) {
    vertical-align: -2px;
  }
  .actions {
    white-space: nowrap;
    text-align: right;
  }
  .actions > * {
    vertical-align: middle;
  }
  .sil {
    display: inline-block;
    margin-right: 6px;
  }
  .filters {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px;
    padding: 10px 14px;
    border-bottom: 1px solid var(--line);
  }
  .rule-sel {
    width: 230px;
  }
  .search {
    flex: 1;
    min-width: 200px;
    height: 32px;
  }
  .more {
    display: flex;
    justify-content: center;
    padding: 10px;
    border-top: 1px solid var(--line);
  }
</style>

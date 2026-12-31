<script lang="ts">
  // Facturas: la lista, subir un PDF (se lee y se revisa antes de guardar), la tarifa que
  // sale de la última factura y la proyección de la próxima.
  import { FileUp, PencilLine, Plus, ReceiptText, Trash2, TrendingUp, TrendingDown } from "@lucide/svelte";
  import PageHeader from "../components/PageHeader.svelte";
  import Banner from "../components/Banner.svelte";
  import Empty from "../components/Empty.svelte";
  import Meter from "../components/Meter.svelte";
  import BillForm from "./BillForm.svelte";
  import { ApiError, get, post, del, errText } from "../lib/api";
  import { resource } from "../lib/resource.svelte";
  import { ask } from "../lib/confirm.svelte";
  import { toast } from "../lib/toast.svelte";
  import { href } from "../lib/router.svelte";
  import { kwh, moneyText, price, join, isoDay, isoDate, num, pctText, setCurrency, month } from "../lib/format";
  import type { Bill, BillResponse, Forecast, ParseResult, Tariff } from "../lib/types";
  import { blankBill } from "../lib/bill";
  import { capLine } from "../lib/status";
  import { tr } from "../lib/i18n";

  const notFound = <T,>(e: unknown): T | null => {
    if (e instanceof ApiError && e.status === 404) return null; // todavía no hay facturas
    throw e;
  };
  const bills = resource(() => get<Bill[]>("/api/billing/bills"));
  const tariff = resource(() => get<Tariff>("/api/billing/tariff").catch(notFound<Tariff>));
  const forecast = resource(() => get<Forecast>("/api/billing/forecast").catch(notFound<Forecast>), { every: 300_000 });

  $effect(() => {
    const c = tariff.data?.currency ?? forecast.data?.currency;
    if (c) setCurrency(c);
  });

  let editing = $state<{ bill: Bill; warnings: string[]; confidence?: Record<string, number> } | null>(null);
  let parsing = $state(false);
  let parseError = $state("");
  let fileInput: HTMLInputElement;

  async function upload(e: Event) {
    const f = (e.currentTarget as HTMLInputElement).files?.[0];
    (e.currentTarget as HTMLInputElement).value = "";
    if (!f) return;
    parsing = true;
    parseError = "";
    try {
      const fd = new FormData();
      fd.append("file", f);
      const r = await post<ParseResult>("/api/billing/parse", fd);
      editing = { bill: r.bill, warnings: r.warnings, confidence: r.confidence };
    } catch (err) {
      parseError = errText(err);
    } finally {
      parsing = false;
    }
  }

  async function edit(b: Bill) {
    // El GET de una factura trae las advertencias de coherencia.
    try {
      const r = await get<BillResponse>(`/api/billing/bills/${b.id}`);
      editing = { bill: r.bill, warnings: r.warnings };
    } catch {
      editing = { bill: structuredClone($state.snapshot(b)) as Bill, warnings: [] };
    }
  }

  function saved() {
    editing = null;
    bills.reload();
    tariff.reload();
    forecast.reload();
  }

  async function remove(b: Bill) {
    if (!(await ask({ title: tr("¿Borrar la factura de {0} a {1}?", isoDay(b.from), isoDay(b.to)), body: tr("Se dejan de usar sus precios para calcular costos. No se puede deshacer."), confirm: tr("Borrar"), danger: true }))) return;
    try {
      await del(`/api/billing/bills/${b.id}`);
      toast(tr("Factura borrada"));
      saved();
    } catch (e) {
      toast(errText(e), "crit", 5000);
    }
  }

  const t = $derived(tariff.data);
  /** "2026-11-30" → "nov 26": el mes en que termina cada factura. */
  const monthOf = (iso: string) => month(isoDate(iso));
  const fc = $derived(forecast.data);
  /** Variación del precio del kWh que se usa hoy (con o sin subsidio) contra la factura anterior. */
  const change = $derived.by(() => {
    if (!t) return null;
    const field = t.marginal.kind === "unsubsidized" ? "kwh_unsubsidized" : "kwh_subsidized";
    return t.changes.find((c) => c.field === field)?.pct ?? null;
  });
  const capText = $derived(capLine(fc));
</script>

<PageHeader title={tr("Facturas")} sub={tr("Facturas de luz cargadas, los precios que salen de la última y la próxima estimada.")} back={{ href: href("energia"), label: tr("Energía") }}>
  <input bind:this={fileInput} type="file" accept="application/pdf,.pdf" hidden onchange={upload} />
  <button class="btn" onclick={() => (editing = { bill: blankBill(), warnings: [] })}><Plus size={14} /> {tr("Cargar a mano")}</button>
  <button class="btn primary" onclick={() => fileInput.click()} disabled={parsing}>
    <FileUp size={14} />
    {parsing ? tr("Leyendo el PDF…") : tr("Subir factura (PDF)")}
  </button>
</PageHeader>

{#if parseError}
  <div class="gap"><Banner text={tr("No se pudo leer el PDF: {0}", parseError)} retry={() => fileInput.click()} /></div>
{/if}

<div class="cards">
  <section class="panel">
    <div class="panel-head">
      <h2>{tr("Tarifa")}</h2>
      {#if t}<span class="sub">{tr("de la factura que termina el {0}", isoDay(t.to))}</span>{/if}
    </div>
    <div class="panel-body">
      {#if tariff.loading}
        <span class="skeleton" style="height: 180px"></span>
      {:else if !t}
        <Empty icon={ReceiptText} title={tr("Sin tarifa")} text={tr("Los precios salen de la última factura. Subí una para que Sentinel calcule el costo de lo que consumís.")} />
      {:else}
        <div class="marginal">
          <span class="label" title={tr("Lo que cuesta un kWh más hoy, con impuestos. Es el precio que usa Energía para el costo. {0}", t.marginal.reason)}>{tr("Precio marginal final")}</span>
          <span class="big num">{price(t.marginal.final)}<span class="unit">/kWh</span></span>
          <span class="why">{t.marginal.kind === "unsubsidized" ? tr("Sin subsidio") : tr("Con subsidio")}{t.marginal.reason ? `: ${t.marginal.reason}` : ""}</span>
          {#if change != null}
            <span class="chg" class:up={change > 0}>
              {#if change > 0}<TrendingUp size={13} />{:else}<TrendingDown size={13} />{/if}
              {tr("{0}{1} el kWh vs. la factura anterior", change >= 0 ? "+" : "−", pctText(Math.abs(change), 1))}
            </span>
          {/if}
        </div>
        <dl class="kv">
          <dt title={tr("Precio del kWh fuera del subsidio, sin impuestos, vigente al final del período.")}>{tr("kWh sin subsidio")}</dt>
          <dd class="num">{t.kwh_unsubsidized.last ? price(t.kwh_unsubsidized.last) : "—"}</dd>
          <dt title={tr("Precio del kWh dentro del tope del subsidio, sin impuestos.")}>{tr("kWh con subsidio")}</dt>
          <dd class="num">{t.kwh_subsidized.last ? price(t.kwh_subsidized.last) : "—"}</dd>
          <dt title={tr("Tope de kWh con subsidio por día. Sale de una factura que lo pasó, o de Settings → Facturas.")}>{tr("Tope del subsidio por día")}</dt>
          <dd class="num">{t.subsidy_cap.known ? num(t.subsidy_cap.kwh_day, 2) : t.subsidy_cap.source === "no_subsidy" ? tr("sin subsidio") : `≥ ${num(t.subsidy_cap.kwh_day, 2)}`}{#if t.subsidy_cap.source !== "no_subsidy"}{" "}<span class="meta">kWh</span>{/if}</dd>
          <dt title={tr("Cargo fijo mensual dividido los días de prorrateo de la distribuidora.")}>{tr("Cargo fijo por día")}</dt>
          <dd class="num">{price(t.fixed_day)}</dd>
          <dt title={t.taxes.map((x) => `${x.name}: ${pctText(x.pct, 2)}`).join(" · ")}>{tr("Impuestos")}</dt>
          <dd class="num">{pctText(t.tax_pct, 1)}</dd>
          <dt>{tr("Alumbrado público")}</dt>
          <dd class="num">{moneyText(t.public_lighting)}</dd>
        </dl>
        {#if t.history.length > 1}
          <h3 class="section-label sub-h">{tr("Precios por factura")}</h3>
          <div class="table-wrap">
            <table class="data hist">
              <thead><tr><th>{tr("Período")}</th><th class="r" title={tr("Precio del kWh fuera del subsidio, sin impuestos")}>{tr("kWh sin subs.")}</th><th class="r" title={tr("Precio del kWh con subsidio, sin impuestos")}>{tr("kWh con subs.")}</th><th class="r">{tr("Fijo por día")}</th></tr></thead>
              <tbody>
                {#each t.history.slice(0, 4) as h (h.bill_id)}
                  <tr>
                    <td>{monthOf(h.to)}</td>
                    <td class="r">{h.kwh_unsubsidized.last ? price(h.kwh_unsubsidized.last) : "—"}</td>
                    <td class="r">{h.kwh_subsidized.last ? price(h.kwh_subsidized.last) : "—"}</td>
                    <td class="r">{price(h.fixed_day)}</td>
                  </tr>
                {/each}
              </tbody>
            </table>
          </div>
        {/if}
      {/if}
    </div>
  </section>

  <section class="panel">
    <div class="panel-head">
      <h2>{tr("Próxima factura")}</h2>
      {#if fc}<span class="sub">{isoDay(fc.from)} – {isoDay(fc.to)}</span>{/if}
    </div>
    <div class="panel-body">
      {#if forecast.loading}
        <span class="skeleton" style="height: 180px"></span>
      {:else if forecast.error && !fc}
        <Banner text={tr("No se pudo estimar: {0}", forecast.error)} retry={forecast.reload} />
      {:else if !fc}
        <Empty icon={ReceiptText} title={tr("Sin estimación")} text={tr("Para estimar la próxima factura hace falta al menos una cargada.")} />
      {:else if fc}
        <div class="fc-top">
          <div>
            <span class="label">{tr("Total estimado")}</span>
            <span class="big num">{moneyText(fc.lines.total)}</span>
            {#if bills.data?.[0]?.total}
              {@const last = bills.data[0].total}
              {@const d = (fc.lines.total / last - 1) * 100}
              <span class="chg" class:up={d > 0}>{tr("{0}{1} vs. la última ({2})", d >= 0 ? "+" : "−", pctText(Math.abs(d)), moneyText(last))}</span>
            {/if}
          </div>
          <div class="days">
            <span class="label">{tr("Día {0} de {1}", Math.floor(fc.elapsed_days), fc.days)}</span>
            <Meter value={fc.elapsed_days} max={fc.days} warn={2} crit={2} label={tr("Días transcurridos del período")} />
          </div>
        </div>
        <div class="cap">
          <div class="cap-row">
            <span title={tr("Consumo estimado de la casa: {0} kWh por día{1}.", num(fc.kwh_day.estimate, 2), fc.kwh_day.measured_now != null ? tr(", ajustado con lo que miden los enchufes") : tr(", según la factura"))}>{tr("{0} a hoy · {1} proyectados", join(kwh(fc.kwh_to_date)), join(kwh(fc.kwh_projected)))}</span>
            {#if fc.subsidy.cap_kwh != null}<span class="meta">{tr("tope {0} kWh", num(fc.subsidy.cap_kwh))}</span>{/if}
          </div>
          {#if fc.subsidy.cap_kwh != null}
            <Meter value={fc.kwh_to_date} max={Math.max(fc.subsidy.cap_kwh, fc.kwh_projected) * 1.05} mark={fc.subsidy.cap_kwh} warn={2} crit={2} label={tr("kWh consumidos contra el tope del subsidio")} />
          {/if}
          <p class="cap-note" class:over={fc.subsidy.passed || fc.subsidy.will_pass}>
            {capText}.{#if fc.subsidy.passed} {tr("Cada kWh más se paga sin subsidio.")}{/if}
          </p>
        </div>
        <div class="table-wrap">
          <table class="data compact">
            <tbody>
              <tr><td>{tr("Cargo fijo")}</td><td class="r">{moneyText(fc.lines.fixed)}</td></tr>
              {#if fc.lines.variable_subsidized.kwh > 0}
                {@const l = fc.lines.variable_subsidized}
                <tr><td>{tr("Con subsidio")} <span class="meta">· {num(l.kwh, 1)} kWh × {price(l.price)}</span></td><td class="r">{moneyText(l.amount)}</td></tr>
              {/if}
              {#if fc.lines.variable_unsubsidized.kwh > 0}
                {@const l = fc.lines.variable_unsubsidized}
                <tr><td>{tr("Sin subsidio")} <span class="meta">· {num(l.kwh, 1)} kWh × {price(l.price)}</span></td><td class="r">{moneyText(l.amount)}</td></tr>
              {/if}
              {#if fc.lines.bonuses}
                <tr><td>{tr("Bonificaciones")}</td><td class="r">{moneyText(fc.lines.bonuses)}</td></tr>
              {/if}
              {#each fc.lines.taxes as tx (tx.name)}
                <tr><td>{tx.name} <span class="meta">· {pctText(tx.pct, 2)}</span></td><td class="r">{moneyText(tx.amount)}</td></tr>
              {/each}
              {#if fc.lines.public_lighting}
                <tr><td>{tr("Alumbrado público")}</td><td class="r">{moneyText(fc.lines.public_lighting)}</td></tr>
              {/if}
            </tbody>
            <tfoot><tr><td>{tr("Total estimado")}</td><td class="r">{moneyText(fc.lines.total)}</td></tr></tfoot>
          </table>
        </div>
        {#if fc.notes.length}
          <ul class="notes">
            {#each fc.notes as n (n)}<li>{n[0].toUpperCase() + n.slice(1)}.</li>{/each}
          </ul>
        {/if}
      {/if}
    </div>
  </section>
</div>

<section class="panel">
  <div class="panel-head">
    <h2>{tr("Facturas cargadas")}</h2>
    {#if bills.data}<span class="sub">{bills.data.length}</span>{/if}
  </div>
  {#if bills.loading}
    <div class="panel-body"><span class="skeleton" style="height: 140px"></span></div>
  {:else if bills.error && !bills.data}
    <div class="panel-body"><Banner text={tr("No se pudo cargar la lista: {0}", bills.error)} retry={bills.reload} /></div>
  {:else if !bills.data?.length}
    <Empty icon={FileUp} title={tr("Todavía no hay facturas")} text={tr("Subí el PDF de tu última factura de luz: Sentinel lee los importes, te los muestra para revisar y con eso calcula el precio del kWh.")}>
      <button class="btn sm primary" onclick={() => fileInput.click()}><FileUp size={14} /> {tr("Subir factura (PDF)")}</button>
    </Empty>
  {:else}
    <div class="table-wrap">
      <table class="data">
        <thead>
          <tr>
            <th>{tr("Período")}</th>
            <th class="r">{tr("Días")}</th>
            <th class="r">kWh</th>
            <th>{tr("Categoría")}</th>
            <th class="r">Total</th>
            <th class="r" title={tr("Total dividido kWh: incluye cargo fijo e impuestos.")}>{tr("$ por kWh")}</th>
            <th>{tr("Vence")}</th>
            <th><span class="sr-only">{tr("Acciones")}</span></th>
          </tr>
        </thead>
        <tbody>
          {#each bills.data as b (b.id)}
            <tr>
              <td>{isoDay(b.from)} – {isoDay(b.to)}</td>
              <td class="r">{b.days}</td>
              <td class="r">{num(b.kwh)}</td>
              <td>{b.category || "—"}</td>
              <td class="r">{moneyText(b.total)}</td>
              <td class="r">{b.kwh ? price(b.total / b.kwh) : "—"}</td>
              <td>{b.due_dates[0] ? isoDay(b.due_dates[0].date) : "—"}</td>
              <td class="actions">
                <button class="icon-btn" title={tr("Editar")} onclick={() => edit(b)}><PencilLine size={14} /></button>
                <button class="icon-btn del" title={tr("Borrar")} onclick={() => remove(b)}><Trash2 size={14} /></button>
              </td>
            </tr>
          {/each}
        </tbody>
      </table>
    </div>
  {/if}
</section>

{#if editing}
  <BillForm bill={editing.bill} warnings={editing.warnings} confidence={editing.confidence} onclose={() => (editing = null)} onsaved={saved} />
{/if}

<style>
  .gap {
    margin-bottom: 12px;
  }
  .cards {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(min(340px, 100%), 1fr));
    gap: 12px;
    margin-bottom: 12px;
    align-items: start;
  }
  .sub-h {
    margin: 18px 0 4px;
  }
  .hist {
    font-size: 12.5px;
  }
  .hist th:first-child,
  .hist td:first-child {
    padding-left: 0;
  }
  .hist th:last-child,
  .hist td:last-child {
    padding-right: 0;
  }
  .label {
    display: block;
    font-size: 12px;
    color: var(--text-2);
  }
  .label:global([data-tip]) {
    text-decoration: underline dotted var(--text-3);
    text-underline-offset: 3px;
    cursor: help;
    width: fit-content;
  }
  .big {
    display: block;
    font-size: 24px;
    font-weight: 500;
    letter-spacing: -0.02em;
    margin: 2px 0;
  }
  .big .unit {
    font-size: 13px;
    margin-left: 4px;
  }
  .chg {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    font-size: 12px;
    color: var(--text-2);
  }
  .chg :global(svg) {
    color: var(--ok);
  }
  .chg.up :global(svg) {
    color: var(--warn);
  }
  .marginal {
    padding-bottom: 12px;
    margin-bottom: 12px;
    border-bottom: 1px solid var(--line);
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
  .fc-top {
    display: grid;
    grid-template-columns: 1fr minmax(100px, 160px);
    gap: 16px;
    align-items: end;
    margin-bottom: 14px;
  }
  .days {
    display: flex;
    flex-direction: column;
    gap: 6px;
  }
  .cap {
    display: flex;
    flex-direction: column;
    gap: 6px;
    margin-bottom: 12px;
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
  .compact td {
    padding: 5px 0;
    white-space: normal;
  }
  .compact tbody tr:hover td {
    background: none;
  }
  .actions {
    width: 72px;
    text-align: right;
  }
  .del:hover {
    color: var(--crit);
  }
  .why {
    display: block;
    font-size: 12px;
    color: var(--text-2);
    margin-bottom: 4px;
  }
  .notes {
    margin: 10px 0 0;
    padding-left: 16px;
    font-size: 12px;
    color: var(--text-2);
    display: flex;
    flex-direction: column;
    gap: 2px;
  }
</style>

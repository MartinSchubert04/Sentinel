<script lang="ts">
  // Formulario de revisión de una factura: lo que leyó el parser (o vacío para cargar a
  // mano), con los campos de internal/billing.Bill editables, las advertencias arriba, los
  // campos dudosos marcados y los chequeos de suma que hace el backend.
  import { Plus, Trash2, Calculator } from "@lucide/svelte";
  import Drawer from "../components/Drawer.svelte";
  import Banner from "../components/Banner.svelte";
  import { post, put, del, errText } from "../lib/api";
  import { ask } from "../lib/confirm.svelte";
  import { toast } from "../lib/toast.svelte";
  import { moneyText, num } from "../lib/format";
  import { billSums, daysBetween, near } from "../lib/bill";
  import type { Bill, BillResponse } from "../lib/types";

  let {
    bill,
    warnings = [],
    confidence,
    onclose,
    onsaved,
  }: { bill: Bill; warnings?: string[]; confidence?: Record<string, number>; onclose: () => void; onsaved: () => void } = $props();

  // Copia editable (la original no se toca hasta guardar).
  // svelte-ignore state_referenced_locally
  let b = $state<Bill>(structuredClone($state.snapshot(bill)) as Bill);
  let saving = $state(false);
  let error = $state("");
  // svelte-ignore state_referenced_locally
  const isNew = !bill.id;

  function onDates() {
    const d = daysBetween(b.from, b.to);
    if (d > 0) b.days = d;
  }

  /** Campo que el parser leyó sin poder verificar (o no encontró). */
  function doubt(key: string): string | undefined {
    const c = confidence?.[key];
    if (c == null || c >= 0.8) return undefined;
    return c === 0 ? "No se encontró en el PDF: completalo a mano." : "Se leyó pero no cierra con otros datos de la factura: revisalo.";
  }

  const s = $derived(billSums(b));
  const totalOk = $derived(!b.total || near(s.total, b.total));

  async function save() {
    saving = true;
    error = "";
    const body = $state.snapshot(b) as Bill;
    try {
      const r = isNew ? await post<BillResponse>("/api/billing/bills", body) : await put<BillResponse>(`/api/billing/bills/${b.id}`, body);
      toast(r.warnings.length ? `Guardada, con ${r.warnings.length} ${r.warnings.length === 1 ? "cosa" : "cosas"} que no cierran` : isNew ? "Factura guardada" : "Cambios guardados", r.warnings.length ? "info" : "ok");
      onsaved();
    } catch (e) {
      error = errText(e);
    } finally {
      saving = false;
    }
  }

  async function remove() {
    if (!(await ask({ title: "¿Borrar esta factura?", body: "Se dejan de usar sus precios para calcular costos. No se puede deshacer.", confirm: "Borrar", danger: true }))) return;
    try {
      await del(`/api/billing/bills/${b.id}`);
      toast("Factura borrada");
      onsaved();
    } catch (e) {
      error = errText(e);
    }
  }
</script>

{#snippet numField(label: string, key: string, get: () => number, set: (v: number) => void, help?: string, step = "any")}
  {@const d = doubt(key)}
  <label class="field" class:doubt={!!d}>
    <span class="label" title={help}>{label}</span>
    <input type="number" {step} value={get()} oninput={(e) => set(e.currentTarget.valueAsNumber || 0)} title={d} />
  </label>
{/snippet}

{#snippet calc(label: string, value: number, apply: () => void, ok: boolean)}
  <p class="check" class:warn={!ok}>
    {label}: <span class="num">{moneyText(value)}</span>
    {#if !ok}<button class="btn sm ghost" onclick={apply} title="Usar el valor calculado"><Calculator size={13} /> Usar este</button>{/if}
  </p>
{/snippet}

{#snippet items(list: { name: string; amount: number }[], what: string)}
  {#if list.length}
    <table class="edit">
      <tbody>
        {#each list as d, i (i)}
          <tr>
            <td><input type="text" bind:value={d.name} placeholder="Concepto" aria-label="{what} {i + 1}" /></td>
            <td class="amt"><input type="number" step="any" bind:value={d.amount} aria-label="Monto de {what.toLowerCase()} {i + 1}" /></td>
            <td><button class="icon-btn" title="Quitar" onclick={() => list.splice(i, 1)}><Trash2 size={14} /></button></td>
          </tr>
        {/each}
      </tbody>
    </table>
  {/if}
{/snippet}

<Drawer title={isNew ? "Revisar factura" : "Editar factura"} {onclose} width={700}>
  {#if warnings.length}
    <Banner tone="warn">
      <strong>Revisá estos datos antes de guardar:</strong>
      <ul class="warn-list">
        {#each warnings as w (w)}<li>{w[0].toUpperCase() + w.slice(1)}.</li>{/each}
      </ul>
    </Banner>
  {/if}
  {#if confidence}<p class="meta">Los campos con borde amarillo no se pudieron verificar contra otro dato de la factura.</p>{/if}
  {#if error}<Banner text={error} />{/if}

  <fieldset>
    <legend class="section-label">Período</legend>
    <div class="grid g4">
      <label class="field" class:doubt={!!doubt("from")}>
        <span class="label">Desde</span>
        <input type="date" bind:value={b.from} onchange={onDates} title={doubt("from")} />
      </label>
      <label class="field" class:doubt={!!doubt("to")}>
        <span class="label" title="Día de la lectura del medidor.">Hasta</span>
        <input type="date" bind:value={b.to} onchange={onDates} title={doubt("to")} />
      </label>
      {@render numField("Días", "days", () => b.days, (v) => (b.days = v), "Días facturados: hasta menos desde.", "1")}
      <label class="field">
        <span class="label" title="Categoría tarifaria que figura en la factura (por ejemplo T1-R2).">Categoría</span>
        <input type="text" bind:value={b.category} />
      </label>
      <label class="field">
        <span class="label">Emisión</span>
        <input type="date" bind:value={b.issue_date} />
      </label>
      <label class="field">
        <span class="label" title="Mensual o bimestral.">Ciclo</span>
        <input type="text" bind:value={b.cycle} />
      </label>
    </div>
  </fieldset>

  <fieldset>
    <legend class="section-label">Consumo</legend>
    <div class="grid g4">
      {@render numField("kWh del período", "kwh", () => b.kwh, (v) => (b.kwh = v))}
      {@render numField("Lectura anterior", "meter_prev", () => b.meter_prev ?? 0, (v) => (b.meter_prev = v))}
      {@render numField("Lectura actual", "meter_curr", () => b.meter_curr ?? 0, (v) => (b.meter_curr = v))}
    </div>
  </fieldset>

  <fieldset>
    <legend class="section-label">Cargo fijo</legend>
    <div class="grid g4">
      {@render numField("Cargo fijo", "fixed", () => b.fixed.amount, (v) => (b.fixed.amount = v), "Cargo fijo del período, sin impuestos.")}
      {@render numField("Días por mes", "fixed.divisor", () => b.fixed.divisor, (v) => (b.fixed.divisor = v), "Con cuántos días de mes prorratea la distribuidora el cargo fijo (Edenor: 30,5).")}
    </div>
    {#if b.fixed.tramos.length}
      <table class="edit">
        <thead><tr><th>Días</th><th>Precio mensual</th><th></th></tr></thead>
        <tbody>
          {#each b.fixed.tramos as t, i (i)}
            <tr>
              <td><input type="number" bind:value={t.days} aria-label="Días del tramo {i + 1} del cargo fijo" /></td>
              <td><input type="number" step="any" bind:value={t.price_month} aria-label="Precio mensual del tramo {i + 1} del cargo fijo" /></td>
              <td><button class="icon-btn" title="Quitar tramo" onclick={() => b.fixed.tramos.splice(i, 1)}><Trash2 size={14} /></button></td>
            </tr>
          {/each}
        </tbody>
      </table>
    {/if}
    <button class="btn sm ghost add" onclick={() => b.fixed.tramos.push({ days: b.days, price_month: 0 })}><Plus size={14} /> Agregar tramo de precio</button>
    {#if b.fixed.tramos.length}{@render calc("Según los tramos", s.fixedTramos, () => (b.fixed.amount = Math.round(s.fixedTramos * 100) / 100), near(s.fixedTramos, b.fixed.amount))}{/if}
  </fieldset>

  <fieldset>
    <legend class="section-label">Cargo variable</legend>
    <table class="edit">
      <thead><tr><th>Con subsidio</th><th>kWh</th><th>Precio por kWh</th><th>Días</th><th class="r">Subtotal</th><th></th></tr></thead>
      <tbody>
        {#each b.variable as t, i (i)}
          <tr>
            <td><input type="checkbox" bind:checked={t.subsidized} aria-label="Tramo {i + 1} con subsidio" /></td>
            <td><input type="number" step="any" bind:value={t.kwh} aria-label="kWh del tramo {i + 1}" /></td>
            <td><input type="number" step="any" bind:value={t.price_kwh} aria-label="Precio por kWh del tramo {i + 1}" /></td>
            <td><input type="number" bind:value={t.days} aria-label="Días del tramo {i + 1}" /></td>
            <td class="r num">{moneyText((t.kwh || 0) * (t.price_kwh || 0))}</td>
            <td><button class="icon-btn" title="Quitar tramo" onclick={() => b.variable.splice(i, 1)}><Trash2 size={14} /></button></td>
          </tr>
        {/each}
      </tbody>
    </table>
    <button class="btn sm ghost add" onclick={() => b.variable.push({ subsidized: false, kwh: 0, price_kwh: 0, days: b.days })}><Plus size={14} /> Agregar tramo</button>
    {#if b.variable.length && Math.abs(s.varKwh - b.kwh) > 0.05}<p class="check warn">Los tramos suman {num(s.varKwh, 2)} kWh y el consumo es {num(b.kwh, 2)} kWh.</p>{/if}
    <div class="grid g4">
      {@render numField("Subtotal con subsidio", "variable_subsidized", () => b.variable_subsidized, (v) => (b.variable_subsidized = v))}
      {@render numField("Subtotal sin subsidio", "variable_unsubsidized", () => b.variable_unsubsidized, (v) => (b.variable_unsubsidized = v))}
    </div>
    {#if !near(s.varSub, b.variable_subsidized) || !near(s.varUns, b.variable_unsubsidized)}
      <p class="check warn">
        Los tramos dan {moneyText(s.varSub)} con subsidio y {moneyText(s.varUns)} sin subsidio.
        <button class="btn sm ghost" onclick={() => ((b.variable_subsidized = Math.round(s.varSub * 100) / 100), (b.variable_unsubsidized = Math.round(s.varUns * 100) / 100))}><Calculator size={13} /> Usar estos</button>
      </p>
    {/if}
  </fieldset>


  <fieldset>
    <legend class="section-label">Bonificaciones y conceptos eléctricos</legend>
    <p class="meta">Bonificaciones en negativo si restan. Los conceptos eléctricos son la base de los impuestos.</p>
    {@render items(b.bonuses, "Bonificación")}
    <button class="btn sm ghost add" onclick={() => b.bonuses.push({ name: "", amount: 0 })}><Plus size={14} /> Agregar bonificación</button>
    <div class="grid g4">
      {@render numField("Otros conceptos", "other_concepts", () => b.other_concepts, (v) => (b.other_concepts = v))}
      {@render numField("Conceptos eléctricos", "electric_total", () => b.electric_total, (v) => (b.electric_total = v), "Cargo fijo + variable + bonificaciones + otros: la base sobre la que se calculan los impuestos.")}
    </div>
    {@render calc("Fijo, variable y bonificaciones suman", s.electric, () => (b.electric_total = Math.round(s.electric * 100) / 100), near(s.electric, b.electric_total))}
  </fieldset>

  <fieldset>
    <legend class="section-label">Impuestos</legend>
    <table class="edit">
      <thead><tr><th>Nombre</th><th>%</th><th>Monto</th><th></th></tr></thead>
      <tbody>
        {#each b.taxes as t, i (i)}
          <tr>
            <td><input type="text" bind:value={t.name} aria-label="Nombre del impuesto {i + 1}" /></td>
            <td><input type="number" step="any" bind:value={t.pct} aria-label="Porcentaje del impuesto {i + 1}" /></td>
            <td><input type="number" step="any" bind:value={t.amount} aria-label="Monto del impuesto {i + 1}" /></td>
            <td><button class="icon-btn" title="Quitar impuesto" onclick={() => b.taxes.splice(i, 1)}><Trash2 size={14} /></button></td>
          </tr>
        {/each}
      </tbody>
    </table>
    <button class="btn sm ghost add" onclick={() => b.taxes.push({ name: "", pct: 0, amount: 0 })}><Plus size={14} /> Agregar impuesto</button>
    <div class="grid g4">
      {@render numField("Total de impuestos", "taxes_total", () => b.taxes_total, (v) => (b.taxes_total = v))}
    </div>
    {@render calc("Los impuestos suman", s.taxes, () => (b.taxes_total = Math.round(s.taxes * 100) / 100), near(s.taxes, b.taxes_total))}
  </fieldset>

  <fieldset>
    <legend class="section-label">Ajustes y saldo</legend>
    <p class="meta">Correcciones y bonificaciones fuera de la base imponible.</p>
    {@render items(b.adjustments, "Ajuste")}
    <button class="btn sm ghost add" onclick={() => b.adjustments.push({ name: "", amount: 0 })}><Plus size={14} /> Agregar ajuste</button>
    <div class="grid g4">
      {@render numField("Total de ajustes", "adjustments_total", () => b.adjustments_total, (v) => (b.adjustments_total = v))}
      {@render numField("Saldo anterior", "previous_balance", () => b.previous_balance, (v) => (b.previous_balance = v))}
      {@render numField("Subtotal", "subtotal", () => b.subtotal, (v) => (b.subtotal = v), "Conceptos eléctricos + impuestos + ajustes + saldo anterior. Vacío (0) = se calcula.")}
    </div>
  </fieldset>

  <fieldset>
    <legend class="section-label">Total</legend>
    <div class="grid g4">
      {@render numField("Alumbrado público", "public_lighting", () => b.public_lighting, (v) => (b.public_lighting = v), "Tasa municipal: un monto fijo por factura.")}
      {@render numField("Subsidio informado", "subsidy_informed", () => b.subsidy_informed, (v) => (b.subsidy_informed = v), "Lo que la factura dice que te ahorraste por el subsidio del Estado. No suma al total: es informativo.")}
      {@render numField("Total a pagar", "total", () => b.total, (v) => (b.total = v))}
    </div>
  </fieldset>

  <fieldset>
    <legend class="section-label">Vencimientos</legend>
    {#if b.due_dates.length}
      <table class="edit">
        <tbody>
          {#each b.due_dates as d, i (i)}
            <tr>
              <td><input type="date" bind:value={d.date} aria-label="Fecha del vencimiento {i + 1}" /></td>
              <td class="amt"><input type="number" step="any" bind:value={d.amount} aria-label="Monto del vencimiento {i + 1}" /></td>
              <td><button class="icon-btn" title="Quitar vencimiento" onclick={() => b.due_dates.splice(i, 1)}><Trash2 size={14} /></button></td>
            </tr>
          {/each}
        </tbody>
      </table>
    {/if}
    <button class="btn sm ghost add" onclick={() => b.due_dates.push({ date: "", amount: b.total })}><Plus size={14} /> Agregar vencimiento</button>
  </fieldset>

  <label class="field">
    <span class="label">Notas</span>
    <input type="text" bind:value={b.notes} placeholder="Opcional" />
  </label>

  <div class="sum" class:bad={!totalOk}>
    <span>Subtotal más alumbrado</span>
    <span class="num">{moneyText(s.total)}</span>
    <span>Total de la factura</span>
    <span class="num">{moneyText(b.total)}</span>
  </div>
  {#if !totalOk}
    <p class="check warn">No coincide con el total ({moneyText(s.total - b.total)} de diferencia). Se puede guardar igual: queda la advertencia.</p>
  {/if}

  {#snippet footer()}
    {#if !isNew}<button class="btn danger" onclick={remove}><Trash2 size={14} /> Borrar</button>{/if}
    <span style="flex: 1"></span>
    <button class="btn" onclick={onclose}>Cancelar</button>
    <button class="btn primary" onclick={save} disabled={saving}>{saving ? "Guardando…" : "Guardar"}</button>
  {/snippet}
</Drawer>

<style>
  fieldset {
    border: 0;
    margin: 0;
    padding: 0;
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  legend {
    padding: 0;
    margin-bottom: 8px;
  }
  .grid {
    display: grid;
    gap: 10px 12px;
  }
  .g4 {
    grid-template-columns: repeat(auto-fill, minmax(140px, 1fr));
  }
  .warn-list {
    margin: 4px 0 0;
    padding-left: 18px;
  }
  table.edit {
    width: 100%;
    border-collapse: collapse;
  }
  table.edit th {
    text-align: left;
    font-size: 12px;
    font-weight: 550;
    color: var(--text-2);
    padding: 0 6px 4px 0;
  }
  table.edit td {
    padding: 3px 6px 3px 0;
  }
  table.edit td:last-child {
    width: 32px;
    padding-right: 0;
  }
  table.edit .r {
    text-align: right;
    white-space: nowrap;
    font-size: 12.5px;
  }
  .amt {
    width: 160px;
  }
  .add {
    align-self: flex-start;
  }
  .check {
    font-size: 12.5px;
  }
  .check.warn {
    color: var(--warn);
  }
  .sum {
    display: grid;
    grid-template-columns: 1fr auto;
    gap: 4px 16px;
    padding: 10px 12px;
    border: 1px solid var(--line-strong);
    border-radius: var(--radius-sm);
    background: var(--surface-2);
    font-size: 13px;
  }
  .sum.bad {
    border-color: color-mix(in srgb, var(--warn) 50%, transparent);
  }
  .sum .num {
    text-align: right;
  }
  .check {
    display: flex;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;
    color: var(--text-2);
  }
  .doubt input {
    border-color: color-mix(in srgb, var(--warn) 70%, transparent);
  }
</style>

<script lang="ts">
  // Editor de reglas: cada regla en un renglón con su interruptor, el umbral y el "For"
  // en el lugar, la severity y las exclusiones. Las de logs llevan además nombre, búsqueda y
  // ventana, y se pueden agregar y borrar. Se guarda todo junto (como una sección de Settings);
  // antes de guardar, las búsquedas de logs se prueban contra /api/logs/search.
  import { CircleAlert, CircleHelp, ListChecks, Plus, Save, Trash2, ScrollText } from "@lucide/svelte";
  import Section from "../../components/Section.svelte";
  import Banner from "../../components/Banner.svelte";
  import Select from "../../components/Select.svelte";
  import Switch from "../../components/Switch.svelte";
  import { ApiError, get, put, errText } from "../../lib/api";
  import { has } from "../../lib/app.svelte";
  import { resource } from "../../lib/resource.svelte";
  import { href } from "../../lib/router.svelte";
  import { toast } from "../../lib/toast.svelte";
  import { num } from "../../lib/format";
  import type { AlertKind, AlertRule, AlertRules, AlertRuleView, Severity } from "../../lib/types";
  import { tr } from "../../lib/i18n";

  const doc = resource(() => get<AlertRules>("/api/alerts/rules"));

  /** Borrador: lo que se edita (con los minutos ya convertidos para los campos). */
  interface Draft extends AlertRule {
    title: string;
    meta: AlertKind;
    active: number;
    forMin: number;
    windowMin: number;
    excludeText: string;
  }
  let draft = $state<Draft[]>([]);
  let saved = $state("");
  let errors = $state<Record<string, string>>({});
  let error = $state("");
  let saving = $state(false);
  let loadedAt = 0;

  const toDraft = (r: AlertRuleView): Draft => ({
    ...structuredClone($state.snapshot(r) as AlertRuleView),
    forMin: Math.round(r.for / 6) / 10,
    windowMin: Math.round((r.window ?? 300) / 6) / 10,
    excludeText: r.exclude.join(", "),
  });
  const toRule = (d: Draft): AlertRule => ({
    id: d.id,
    kind: d.kind,
    name: d.name,
    enabled: d.enabled,
    severity: d.severity,
    threshold: Number(d.threshold) || 0,
    for: Math.round((Number(d.forMin) || 0) * 60),
    window: d.kind === "logs" ? Math.round((Number(d.windowMin) || 0) * 60) : undefined,
    query: d.kind === "logs" ? d.query : undefined,
    exclude: d.excludeText
      .split(/[,\n]/)
      .map((s) => s.trim())
      .filter(Boolean),
  });
  const sig = (l: Draft[]) => JSON.stringify(l.map(toRule));

  $effect(() => {
    if (doc.data && doc.at !== loadedAt) {
      loadedAt = doc.at;
      draft = doc.data.rules.map(toDraft);
      saved = sig(draft);
    }
  });
  const dirty = $derived(!!doc.data && sig(draft) !== saved);

  const SEV: { value: Severity; label: string }[] = [
    { value: "info", label: "Info" },
    { value: "warn", label: "Warn" },
    { value: "crit", label: "Critical" },
  ];
  const SOURCE_MODULE: Record<string, string> = { hosts: "hosts", power: "power", apps: "apps", home: "home", billing: "billing", security: "security", logs: "logs" };

  function addLogRule() {
    const base = doc.data!.logs_rule;
    const meta = doc.data!.rules.find((r) => r.kind === "logs")?.meta ?? ({ kind: "logs", title: tr("Patrón en logs"), help: "", source: "logs", threshold: true, unit: tr("líneas") } as AlertKind);
    draft.push({
      ...structuredClone($state.snapshot(base) as AlertRule),
      id: "",
      name: "",
      query: "",
      title: tr("Patrón en logs"),
      meta,
      active: 0,
      forMin: 0,
      windowMin: (base.window ?? 300) / 60,
      excludeText: "",
    });
  }

  function discard() {
    draft = doc.data!.rules.map(toDraft);
    errors = {};
    error = "";
  }

  /** Prueba cada búsqueda de logs: si la sintaxis está mal, el error queda en su campo. */
  async function checkQueries(): Promise<boolean> {
    let ok = true;
    const now = Date.now();
    for (const [i, d] of draft.entries()) {
      if (d.kind !== "logs") continue;
      if (!d.name?.trim()) {
        errors[`${ekey(d, i)}.name`] = tr("Falta el nombre.");
        ok = false;
      }
      if (!(Number(d.windowMin) >= 1 && Number(d.windowMin) <= 1440)) {
        errors[`${ekey(d, i)}.window`] = tr("Entre 1 y 1440 minutos.");
        ok = false;
      }
      if (!d.query?.trim()) {
        errors[`${ekey(d, i)}.query`] = tr("Falta la búsqueda.");
        ok = false;
        continue;
      }
      if (!has("logs")) continue;
      try {
        await get(`/api/logs/search?${new URLSearchParams({ q: d.query, limit: "1", from: String(now - 60_000), to: String(now) })}`);
      } catch (e) {
        if (e instanceof ApiError && e.status === 400) {
          errors[`${ekey(d, i)}.query`] = e.message;
          ok = false;
        }
      }
    }
    return ok;
  }

  async function save() {
    saving = true;
    errors = {};
    error = "";
    try {
      if (!(await checkQueries())) {
        error = tr("Hay reglas de logs con errores. No se guardó nada.");
        return;
      }
      const r = await put<AlertRules>("/api/alerts/rules", draft.map(toRule));
      doc.set(r);
      draft = r.rules.map(toDraft);
      saved = sig(draft);
      toast(tr("Reglas guardadas"));
    } catch (e) {
      if (e instanceof ApiError && e.errors) errors = e.errors;
      error = errText(e);
    } finally {
      saving = false;
    }
  }

  /** Clave de errores de una regla: su id o, si es nueva, su posición. */
  const ekey = (d: Draft, i: number) => d.id || `new${i}`;
</script>

{#snippet err(msg: string | undefined)}
  {#if msg}<span class="error"><CircleAlert size={13} />{msg}</span>{/if}
{/snippet}

<Section title={tr("Reglas")} icon={ListChecks} sub={doc.data ? tr("{0} de {1} prendidas", draft.filter((d) => d.enabled).length, draft.length) : ""} flush>
  <p class="intro">{tr("Cada regla se evalúa sola; \"For\" es cuánto tiene que durar antes de pasar a firing. Los avisos salen por los canales de")} <a href={href("settings", "alerts")}>{tr("Settings → Alertas")}</a>.</p>
  {#if doc.loading}
    <div class="panel-body"><span class="skeleton" style="height: 300px"></span></div>
  {:else if doc.error && !doc.data}
    <div class="panel-body"><Banner text={tr("No se pudieron cargar las reglas: {0}", doc.error)} retry={doc.reload} /></div>
  {:else}
    {#if error}<div class="panel-body"><Banner text={error} /></div>{/if}
    <ul class="rules">
      {#each draft as d, i (d.id || "new" + i)}
        {@const m = d.meta}
        {@const off = !has(SOURCE_MODULE[m.source] ?? m.source)}
        <li class:disabled={!d.enabled}>
          <div class="head">
            <Switch bind:checked={d.enabled} label={tr("Prender o apagar: {0}", d.kind === 'logs' ? d.name || tr("regla de logs") : d.title)} />
            <div class="name">
              {#if d.kind === "logs"}
                <span class="kind"><ScrollText size={13} /> {tr("Patrón en logs")}</span>
              {:else}
                <span class="t">{d.title}</span>
              {/if}
              <span class="help" title={m.help + (m.hysteresis ? " " + m.hysteresis : "")}><CircleHelp size={13} /></span>
              {#if d.active}<span class="chip warn" title={tr("Alertas abiertas de esta regla")}>{d.active} {d.active === 1 ? tr("abierta") : tr("abiertas")}</span>{/if}
              {#if off}<span class="chip" title={tr("El server no tiene el módulo de donde sale el dato")}>{tr("Sin datos")}</span>{/if}
            </div>
            <span class="grow"></span>
            <div class="sev"><Select compact bind:value={d.severity} options={SEV} label={tr("Severity de {0}", d.title)} /></div>
            {#if d.kind === "logs"}
              <button class="icon-btn del" title={tr("Borrar esta regla")} aria-label={tr("Borrar esta regla")} onclick={() => draft.splice(i, 1)}><Trash2 size={14} /></button>
            {/if}
          </div>
          <p class="desc">{m.help}</p>
          <div class="fields">
            {#if d.kind === "logs"}
              <label class="field name-f">
                <span class="label">{tr("Nombre")}</span>
                <input bind:value={d.name} placeholder={tr("Errores de nginx")} maxlength="60" aria-invalid={!!errors[`${ekey(d, i)}.name`]} />
                {@render err(errors[`${ekey(d, i)}.name`])}
              </label>
              <label class="field query-f">
                <span class="label">{tr("Búsqueda (sintaxis de Logs)")}</span>
                <input class="mono" bind:value={d.query} placeholder="level:>=error unit:nginx" spellcheck="false" aria-invalid={!!errors[`${ekey(d, i)}.query`]} />
                {@render err(errors[`${ekey(d, i)}.query`])}
              </label>
            {/if}
            {#if m.threshold}
              <label class="field small">
                <span class="label">{d.kind === "logs" ? tr("Más de") : tr("Umbral")}</span>
                <span class="inbox"><input type="number" bind:value={d.threshold} min={m.min} max={m.max} aria-invalid={!!errors[`${ekey(d, i)}.threshold`]} /><span>{m.unit}</span></span>
                {@render err(errors[`${ekey(d, i)}.threshold`])}
              </label>
            {:else if d.kind === "host_temp"}
              <div class="field">
                <span class="label">{tr("Umbral")}</span>
                <span class="static num">{num(doc.data?.temp_warn ?? 80)} °C <a class="meta" href={href("settings", "hosts")}>Settings → Hosts</a></span>
              </div>
            {/if}
            {#if d.kind === "logs"}
              <label class="field small">
                <span class="label">{tr("En")}</span>
                <span class="inbox"><input type="number" bind:value={d.windowMin} min="1" max="1440" step="1" aria-invalid={!!errors[`${ekey(d, i)}.window`]} /><span>min</span></span>
                {@render err(errors[`${ekey(d, i)}.window`])}
              </label>
            {:else if d.kind !== "subsidy_cap"}
              <label class="field small">
                <span class="label">For</span>
                <span class="inbox"><input type="number" bind:value={d.forMin} min="0" max="10080" step="1" aria-invalid={!!errors[`${ekey(d, i)}.for`]} /><span>min</span></span>
                {@render err(errors[`${ekey(d, i)}.for`])}
              </label>
            {/if}
            {#if m.exclude}
              <label class="field ex-f">
                <span class="label">{tr("Excluir")}</span>
                <input bind:value={d.excludeText} placeholder={m.exclude} title={tr("{0}, separados por coma. Vale * como comodín.", m.exclude)} />
                {@render err(errors[`${ekey(d, i)}.exclude`])}
              </label>
            {/if}
          </div>
        </li>
      {/each}
    </ul>
    <div class="actions" class:on={dirty}>
      {#if has("logs")}<button class="btn sm" onclick={addLogRule}><Plus size={14} /> {tr("Agregar regla de logs")}</button>{/if}
      <span class="meta">{dirty ? tr("Hay cambios sin guardar.") : tr("Sin cambios.")}</span>
      <button class="btn sm" onclick={discard} disabled={!dirty || saving}>{tr("Descartar")}</button>
      <button class="btn sm primary" onclick={save} disabled={!dirty || saving}><Save size={13} /> {saving ? tr("Guardando…") : tr("Guardar")}</button>
    </div>
  {/if}
</Section>

<style>
  .intro {
    margin: 0;
    padding: 8px 14px;
    font-size: 12px;
    color: var(--text-2);
    border-bottom: 1px solid var(--line);
  }
  .intro a {
    color: var(--text);
    text-decoration: underline;
  }
  .rules {
    list-style: none;
    margin: 0;
    padding: 0;
  }
  .rules li {
    padding: 12px 14px;
    border-bottom: 1px solid var(--line);
  }
  .rules li.disabled .desc,
  .rules li.disabled .fields {
    opacity: 0.55;
  }
  .head {
    display: flex;
    align-items: center;
    gap: 10px;
    flex-wrap: wrap;
  }
  .name {
    display: flex;
    align-items: center;
    gap: 7px;
    min-width: 0;
  }
  .t {
    font-weight: 600;
  }
  .kind {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    font-weight: 600;
  }
  .help {
    display: inline-grid;
    color: var(--text-3);
    cursor: help;
  }
  .grow {
    flex: 1;
  }
  .sev {
    width: 120px;
  }
  .desc {
    margin: 4px 0 8px 43px;
    font-size: 12.5px;
    color: var(--text-2);
    max-width: 90ch;
  }
  .fields {
    display: flex;
    flex-wrap: wrap;
    gap: 10px 14px;
    margin-left: 43px;
  }
  .field.small {
    width: 130px;
  }
  .name-f {
    width: 220px;
  }
  .query-f {
    flex: 1;
    min-width: 260px;
  }
  .ex-f {
    flex: 1;
    min-width: 220px;
    max-width: 480px;
  }
  .inbox span {
    font-size: 12px;
    white-space: nowrap;
  }
  .static {
    display: flex;
    white-space: nowrap;
    align-items: center;
    gap: 8px;
    height: 34px;
    font-size: 13px;
  }
  .icon-btn.del:hover {
    color: var(--crit);
  }
  .actions {
    display: flex;
    align-items: center;
    justify-content: flex-end;
    gap: 8px;
    padding: 8px 14px;
  }
  .actions .meta {
    margin-left: auto;
  }
  .actions.on .meta {
    color: var(--text-2);
  }
  @media (max-width: 640px) {
    .desc,
    .fields {
      margin-left: 0;
    }
  }
</style>

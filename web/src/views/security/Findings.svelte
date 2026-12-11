<script lang="ts">
  // Pestaña Hallazgos: filtros y los hallazgos agrupados por categoría (un Section por
  // categoría que tenga algo). Se recarga sola cuando termina un escaneo.
  import Section from "../../components/Section.svelte";
  import Seg from "../../components/Seg.svelte";
  import Select from "../../components/Select.svelte";
  import Banner from "../../components/Banner.svelte";
  import Empty from "../../components/Empty.svelte";
  import StateBadge from "../../components/StateBadge.svelte";
  import FindingRow from "./FindingRow.svelte";
  import { get } from "../../lib/api";
  import { resource } from "../../lib/resource.svelte";
  import { SEC_CATEGORIES } from "../../lib/security.svelte";
  import { CAT_ICON } from "./common";
  import type { SecSeverity, SecState, SecurityFinding } from "../../lib/types";
  import { tr } from "../../lib/i18n";

  let { reloadKey, focus = "" }: { reloadKey: string; focus?: string } = $props();

  let sev = $state<"" | SecSeverity>("");
  let stateF = $state<"" | SecState>("open");
  let host = $state("");

  const list = resource(() => {
    const p = new URLSearchParams();
    if (sev) p.set("severity", sev);
    if (stateF) p.set("state", stateF);
    const qs = p.toString();
    return get<SecurityFinding[]>(`/api/security/findings${qs ? "?" + qs : ""}`);
  });

  // Recarga cuando cambia el resumen (terminó un escaneo, hubo un accept) o llega security.findings.
  let lastKey = "";
  $effect(() => {
    const k = reloadKey;
    if (lastKey && k !== lastKey) list.reload();
    lastKey = k;
  });

  // Los hosts del filtro salen de lo que trajo la lista (sin el filtro de host).
  const hosts = $derived([...new Set((list.data ?? []).map((f) => f.host))].sort());
  const hostOpts = $derived([{ value: "", label: tr("Todos los hosts") }, ...hosts.map((h) => ({ value: h, label: h })), ...(host && !hosts.includes(host) ? [{ value: host, label: host }] : [])]);
  const shown = $derived((list.data ?? []).filter((f) => !host || f.host === host));
  const groups = $derived(SEC_CATEGORIES.map((c) => ({ ...c, items: shown.filter((f) => f.category === c.id) })).filter((g) => g.items.length));

  let expanded = $state<Record<string, boolean>>({});
  // Un link a #/seguridad?f=<id> abre ese hallazgo (una sola vez, al llegar). Si no está entre
  // los abiertos (resolved o accepted), se muestran todos los estados para encontrarlo.
  let focusDone = false;
  let stale: SecurityFinding[] | null = null;
  $effect(() => {
    const data = list.data;
    if (!focus || focusDone || !data || data === stale) return;
    if (!data.some((f) => f.id === focus)) {
      if (stateF === "open") {
        stale = data;
        stateF = "";
      } else focusDone = true;
      return;
    }
    focusDone = true;
    expanded[focus] = true;
    queueMicrotask(() => document.getElementById(`finding-${focus}`)?.scrollIntoView({ block: "nearest" }));
  });

  function changed(nf: SecurityFinding) {
    if (list.data) list.set(list.data.map((f) => (f.id === nf.id ? nf : f)));
    list.reload();
  }

  const subOf = (items: SecurityFinding[]) => {
    const n = (s: SecSeverity) => items.filter((f) => f.severity === s).length;
    const parts = [n("crit") && `${n("crit")} critical`, n("warn") && `${n("warn")} warn`, n("info") && `${n("info")} info`].filter(Boolean);
    return `${items.length} · ${parts.join(", ")}`;
  };
  const filtered = $derived(sev !== "" || stateF !== "open" || host !== "");
</script>

<div class="filters panel">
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
      { value: "open", label: tr("Abiertos"), title: tr("Los que cuentan para el score") },
      { value: "accepted", label: "Accepted", title: tr("Los que se dejaron así a propósito: se ven pero no cuentan") },
      { value: "resolved", label: "Resolved", title: tr("Los que ya no aparecen en el último escaneo") },
      { value: "", label: tr("Todos") },
    ]}
  />
  <div class="host-sel"><Select compact bind:value={host} options={hostOpts} label="Host" /></div>
  <span class="grow"></span>
  {#if list.data}<span class="meta num">{shown.length} {shown.length === 1 ? tr("hallazgo") : tr("hallazgos")}</span>{/if}
</div>

{#if list.loading}
  <div class="panel"><div class="panel-body"><span class="skeleton" style="height: 160px"></span></div></div>
{:else if list.error && !list.data}
  <Banner text={tr("No se pudieron cargar los hallazgos: {0}", list.error)} retry={list.reload} />
{:else if !groups.length}
  <div class="panel">
    {#if filtered}
      <Empty title={tr("Ningún hallazgo coincide con los filtros")} text={stateF === "accepted" ? tr("No hay hallazgos con accept.") : stateF === "resolved" ? tr("Todavía no se resolvió ninguno.") : tr("Probá con otra severity, otro estado u otro host.")} />
    {:else}
      <Empty title={tr("No hay hallazgos abiertos")} text={tr("El último escaneo no encontró nada para arreglar. En Checks está todo lo que se miró.")}>
        <StateBadge tone="ok" label={tr("Todo en orden")} />
      </Empty>
    {/if}
  </div>
{:else}
  {#if list.error}<div class="gap"><Banner text={list.error} retry={list.reload} /></div>{/if}
  <div class="stack">
    {#each groups as g (g.id)}
      <Section id="sec-cat-{g.id}" title={g.label} icon={CAT_ICON[g.id]} sub={subOf(g.items)} flush>
        <ul class="rows">
          {#each g.items as f (f.id)}
            <FindingRow {f} open={!!expanded[f.id]} ontoggle={() => (expanded[f.id] = !expanded[f.id])} onchanged={changed} />
          {/each}
        </ul>
      </Section>
    {/each}
  </div>
{/if}

<style>
  .filters {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px;
    padding: 8px 12px;
    margin-bottom: 12px;
  }
  .host-sel {
    width: 200px;
  }
  .grow {
    flex: 1;
  }
  .stack {
    display: grid;
    gap: 12px;
  }
  .gap {
    margin-bottom: 12px;
  }
  .rows {
    list-style: none;
    margin: 0;
    padding: 4px 0;
  }
</style>

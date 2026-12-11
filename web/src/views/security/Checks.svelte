<script lang="ts">
  // Pestaña Checks: todo lo que se miró en el último escaneo, también lo que dio ok, con de
  // dónde salió el dato. Una tabla por categoría.
  import Section from "../../components/Section.svelte";
  import Banner from "../../components/Banner.svelte";
  import Empty from "../../components/Empty.svelte";
  import StateBadge from "../../components/StateBadge.svelte";
  import { get } from "../../lib/api";
  import { resource } from "../../lib/resource.svelte";
  import { SEC_CATEGORIES, SEC_LABEL, SEC_TONE } from "../../lib/security.svelte";
  import { tick } from "../../lib/now.svelte";
  import { ago } from "../../lib/format";
  import { CAT_ICON } from "./common";
  import type { SecurityCheck } from "../../lib/types";
  import { tr, locale } from "../../lib/i18n";

  let { reloadKey }: { reloadKey: string } = $props();

  const list = resource(() => get<SecurityCheck[]>("/api/security/checks"));
  let lastKey = "";
  $effect(() => {
    const k = reloadKey;
    if (lastKey && k !== lastKey) list.reload();
    lastKey = k;
  });

  const groups = $derived(SEC_CATEGORIES.map((c) => ({ ...c, items: (list.data ?? []).filter((x) => x.category === c.id) })).filter((g) => g.items.length));
  const subOf = (items: SecurityCheck[]) => {
    const ok = items.filter((c) => c.result === "ok").length;
    return `${items.length} ${items.length === 1 ? "check" : "checks"} · ${ok} ok`;
  };
</script>

{#if list.loading}
  <div class="panel"><div class="panel-body"><span class="skeleton" style="height: 200px"></span></div></div>
{:else if list.error && !list.data}
  <Banner text={tr("No se pudieron cargar los checks: {0}", list.error)} retry={list.reload} />
{:else if !groups.length}
  <div class="panel"><Empty title={tr("Todavía no se corrió ningún check")} text={tr("Aparecen después del primer escaneo. Probá con Escanear ahora.")} /></div>
{:else}
  {#if list.error}<div class="gap"><Banner text={list.error} retry={list.reload} /></div>{/if}
  <div class="stack">
    {#each groups as g (g.id)}
      <Section id="sec-chk-{g.id}" title={g.label} icon={CAT_ICON[g.id]} sub={subOf(g.items)} flush>
        <div class="table-wrap">
          <table class="data">
            <thead>
              <tr><th class="c-check">Check</th><th class="c-host">Host</th><th class="c-res">{tr("Resultado")}</th><th class="r c-open">{tr("Abiertos")}</th><th>{tr("Nota")}</th><th>{tr("Fuente")}</th><th class="r c-ago">{tr("Corrió")}</th></tr>
            </thead>
            <tbody>
              {#each g.items as c (c.id + "|" + c.host)}
                <tr>
                  <td class="c-check strong">{c.title}</td>
                  <td class="c-host">{c.host}</td>
                  <td class="c-res"><StateBadge tone={SEC_TONE[c.result]} label={SEC_LABEL[c.result]} /></td>
                  <td class="r c-open" class:zero={!c.open}>{c.open}</td>
                  <td class="note ellipsis" title={c.note}>{c.note ?? ""}</td>
                  <td class="src ellipsis" title={c.source}>{c.source}</td>
                  <td class="r c-ago meta" title={c.ran_at ? new Date(c.ran_at).toLocaleString(locale) : tr("Nunca corrió")}>{c.ran_at ? ago(c.ran_at, tick.now) : tr("nunca")}</td>
                </tr>
              {/each}
            </tbody>
          </table>
        </div>
      </Section>
    {/each}
  </div>
{/if}

<style>
  .stack {
    display: grid;
    gap: 12px;
  }
  .gap {
    margin-bottom: 12px;
  }
  table.data {
    table-layout: fixed;
  }
  .c-check {
    width: 26%;
  }
  .c-host {
    width: 13%;
  }
  .c-res {
    width: 92px;
  }
  .c-open {
    width: 76px;
  }
  .c-ago {
    width: 96px;
  }
  .strong {
    color: var(--text);
    font-weight: 600;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  td.c-host {
    color: var(--text-2);
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .zero {
    color: var(--text-3);
  }
  .note {
    color: var(--text-2);
  }
  .src {
    color: var(--text-3);
  }
  @media (max-width: 900px) {
    table.data {
      table-layout: auto;
    }
    .src,
    th:nth-child(6) {
      display: none;
    }
  }
</style>

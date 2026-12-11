<script lang="ts">
  // Tarjeta "Necesita atención" del Resumen: las alertas abiertas, las sin atender primero.
  import { Bell, ChevronRight } from "@lucide/svelte";
  import Section from "../../components/Section.svelte";
  import StateBadge from "../../components/StateBadge.svelte";
  import { alerts, SEV_LABEL, SEV_TONE, stateLabel, alertHref } from "../../lib/alerts.svelte";
  import { tick } from "../../lib/now.svelte";
  import { href } from "../../lib/router.svelte";
  import { ago } from "../../lib/format";
  import { tr } from "../../lib/i18n";

  const MAX = 6;
  // Ya vienen de la más grave a la menos; las que tienen mute o ack van al final.
  const list = $derived([...alerts.data.alerts].sort((a, b) => Number(a.state !== "firing") - Number(b.state !== "firing")));
  const firing = $derived(alerts.data.counts.crit + alerts.data.counts.warn + alerts.data.counts.info);
</script>

{#snippet more()}
  <a class="btn sm ghost" href={href("alertas")}>{tr("Ver Alertas")} <ChevronRight size={14} /></a>
{/snippet}
<Section title={tr("Necesita atención")} icon={Bell} sub={alerts.ready && alerts.data.total ? tr("{0} firing de {1}", firing, alerts.data.total) : ""} actions={more} flush>
  {#if !alerts.ready}
    <div class="panel-body"><span class="skeleton" style="height: 56px"></span></div>
  {:else if !list.length}
    <div class="panel-body ok-all"><StateBadge tone="ok" label={tr("Nada que atender: no hay alertas abiertas")} /></div>
  {:else}
    <ul>
      {#each list.slice(0, MAX) as a (a.id)}
        <li class:dim={a.state !== "firing"}>
          <StateBadge tone={SEV_TONE[a.severity]} label={SEV_LABEL[a.severity]} />
          <a class="ellipsis" href={alertHref(a)}>{a.title}</a>
          <span class="num val ellipsis">{a.text}</span>
          <span class="meta" title={a.state === "firing" ? "" : stateLabel(a)}>{a.state === "firing" ? ago(a.started, tick.now) : stateLabel(a)}</span>
        </li>
      {/each}
    </ul>
    {#if list.length > MAX}<a class="rest" href={href("alertas")}>{tr("y {0} más", list.length - MAX)}</a>{/if}
  {/if}
</Section>

<style>
  .ok-all {
    display: flex;
    align-items: center;
    min-height: 56px;
  }
  ul {
    list-style: none;
    margin: 0;
    padding: 4px 0;
  }
  li {
    display: grid;
    grid-template-columns: 82px minmax(0, 1fr) minmax(60px, 160px) 130px;
    gap: 10px;
    align-items: center;
    min-height: 26px;
    padding: 2px 12px;
  }
  li:hover {
    background: var(--sel);
  }
  li a {
    color: var(--text);
    font-weight: 600;
  }
  li.dim {
    opacity: 0.7;
  }
  .val {
    font-size: 12.5px;
    color: var(--text-2);
  }
  .meta {
    font-size: 12px;
    text-align: right;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .rest {
    display: block;
    padding: 0 14px 10px;
    font-size: 12.5px;
  }
  @media (max-width: 640px) {
    li {
      grid-template-columns: 82px minmax(0, 1fr);
    }
    .val,
    .meta {
      display: none;
    }
  }
</style>

<script lang="ts">
  // Tarjeta chica de Seguridad para el Resumen: un renglón con la nota, crit y warn abiertos
  // y el link a la vista.
  import { Shield, ChevronRight } from "@lucide/svelte";
  import StateBadge from "../../components/StateBadge.svelte";
  import { security } from "../../lib/security.svelte";
  import { tick } from "../../lib/now.svelte";
  import { href } from "../../lib/router.svelte";
  import { ago } from "../../lib/format";
  import { tr } from "../../lib/i18n";

  const s = $derived(security.data);
  const title = $derived(
    !s ? tr("Seguridad") : s.counts.crit || s.counts.warn ? tr("Seguridad: {0} critical, {1} warn", s.counts.crit, s.counts.warn) : tr("Seguridad: sin hallazgos"),
  );
</script>

<section class="panel card" aria-label={title}>
  <div class="panel-head">
    <Shield size={15} />
    <h2>{tr("Seguridad")}</h2>
    {#if !security.ready}
      <span class="skeleton" style="height: 14px; width: 220px"></span>
    {:else if !s}
      <span class="sub" title={security.error}>{tr("Sin datos")}</span>
    {:else}
      <span class="grade num" title={s.how}>{s.grade} · {s.score}/100</span>
      {#if s.counts.crit || s.counts.warn}
        {#if s.counts.crit}<StateBadge tone="crit" label="{s.counts.crit} critical" />{/if}
        {#if s.counts.warn}<StateBadge tone="warn" label="{s.counts.warn} warn" />{/if}
      {:else}
        <StateBadge tone="ok" label={tr("Sin hallazgos")} />
      {/if}
      <span class="sub ellipsis">{s.running ? tr("escaneando…") : s.last_scan ? tr("escaneado {0}", ago(s.last_scan.ended, tick.now)) : tr("sin escanear")}</span>
    {/if}
    <span class="grow"></span>
    <a class="btn sm ghost" href={href("seguridad")}>{tr("Ver Seguridad")} <ChevronRight size={14} /></a>
  </div>
</section>

<style>
  .card .panel-head {
    flex-wrap: wrap;
    border-bottom: 0;
    border-radius: var(--radius);
    gap: 12px;
  }
  .panel-head > :global(svg:first-child) {
    color: var(--text-2);
  }
  .grade {
    font-weight: 650;
    color: var(--text);
  }
</style>

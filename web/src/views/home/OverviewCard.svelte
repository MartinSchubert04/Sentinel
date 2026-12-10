<script lang="ts">
  // Tarjeta chica de Hogar para el Resumen: no disponibles, batería baja y luces prendidas.
  import { House, ChevronRight } from "@lucide/svelte";
  import Banner from "../../components/Banner.svelte";
  import StateBadge from "../../components/StateBadge.svelte";
  import { get } from "../../lib/api";
  import { resource } from "../../lib/resource.svelte";
  import { href } from "../../lib/router.svelte";
  import { num } from "../../lib/format";
  import type { HomeSummary } from "../../lib/types";

  const sum = resource(() => get<HomeSummary>("/api/home/summary"), { every: 60_000 });
  const s = $derived(sum.data);
  const conn = $derived(s?.status.state);
  const down = $derived((s?.unavailable ?? []).filter((g) => g.unavailable > 0 && g.domain));
</script>

<section class="panel">
  <div class="panel-head">
    <House size={15} />
    <h2>Hogar</h2>
    {#if s && conn === "connected"}<span class="sub">{num(s.entities)} entidades</span>{/if}
    <span class="grow"></span>
    <a class="btn sm ghost" href={href("hogar")}>Ver Hogar <ChevronRight size={14} /></a>
  </div>
  <div class="panel-body">
    {#if sum.loading}
      <span class="skeleton" style="height: 56px"></span>
    {:else if sum.error && !s}
      <Banner text="No se pudo cargar Hogar: {sum.error}" retry={sum.reload} />
    {:else if s && !s.status.configured}
      <p class="muted small">Falta conectar Home Assistant. <a href={href("settings", "home")}>Cargá el token en Settings → Hogar</a>.</p>
    {:else if s}
      {#if conn !== "connected"}
        <div class="warn"><StateBadge tone={conn === "connecting" ? "info" : "crit"} label={conn === "connecting" ? "Conectando con Home Assistant…" : "Sin conexión con Home Assistant"} /></div>
      {/if}
      <dl class="nums">
        <div title={down.length ? `En ${down.map((g) => g.name).join(", ")}` : "Todas las entidades responden"}>
          <dt>No disponibles</dt>
          <dd class="num" class:bad={s.unavailable_count > 0}>{num(s.unavailable_count)}</dd>
          {#if down.length}<span class="meta ellipsis">{down[0].name}{down.length > 1 ? ` y ${down.length - 1} más` : ""}</span>{/if}
        </div>
        <div title="Menos de {num(s.battery_low)} %">
          <dt>Batería baja</dt>
          <dd class="num" class:bad={s.low_battery.length > 0}>{num(s.low_battery.length)}</dd>
          {#if s.low_battery.length}<span class="meta ellipsis">{s.low_battery[0].device || s.low_battery[0].name}</span>{/if}
        </div>
        <div>
          <dt>Luces prendidas</dt>
          <dd class="num">{num(s.lights_on.length)}</dd>
          {#if s.lights}<span class="meta">de {num(s.lights)}</span>{/if}
        </div>
      </dl>
    {/if}
  </div>
</section>

<style>
  .panel-head :global(svg) {
    color: var(--text-2);
  }
  .small {
    font-size: 13px;
  }
  .warn {
    margin-bottom: 10px;
  }
  .nums {
    display: grid;
    grid-template-columns: repeat(3, minmax(0, 1fr));
    gap: 12px;
    margin: 0;
  }
  .nums > div {
    display: flex;
    flex-direction: column;
    min-width: 0;
  }
  dt {
    font-size: 12px;
    color: var(--text-2);
  }
  dd {
    margin: 0;
    font-family: var(--mono);
    font-size: 22px;
    font-weight: 500;
  }
  dd.bad::after {
    content: "";
    display: inline-block;
    width: 6px;
    height: 6px;
    border-radius: 50%;
    background: var(--warn);
    margin-left: 6px;
    vertical-align: 5px;
  }
  .meta {
    font-size: 12px;
  }
</style>

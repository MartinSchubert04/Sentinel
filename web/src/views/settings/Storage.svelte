<script lang="ts">
  // Settings → Datos: cuánto ocupa la base contra su tope y cuánto usa cada módulo de su parte.
  import { Database } from "@lucide/svelte";
  import Banner from "../../components/Banner.svelte";
  import Meter from "../../components/Meter.svelte";
  import { get } from "../../lib/api";
  import { resource } from "../../lib/resource.svelte";
  import { href } from "../../lib/router.svelte";
  import { bytesText, pctText } from "../../lib/format";
  import { MODULE_LABEL } from "../../lib/status";
  import type { Storage } from "../../lib/types";
  import { tr } from "../../lib/i18n";

  const st = resource(() => get<Storage>("/api/core/storage"), { every: 60_000 });
  const rows = $derived(
    (st.data?.modules ?? [])
      .map((m) => ({ ...m, allowed: m.share * (st.data?.max_bytes ?? 0) }))
      .sort((a, b) => b.bytes - a.bytes),
  );
</script>

<section class="panel">
  <div class="panel-head">
    <Database size={15} />
    <div>
      <h2>{tr("Datos")}</h2>
      <p class="sub">{tr("La base no pasa del tope: cuando se llena, cada módulo borra lo más viejo de su parte.")}</p>
    </div>
  </div>
  <div class="panel-body">
    {#if st.loading}
      <span class="skeleton" style="height: 140px"></span>
    {:else if st.error && !st.data}
      <Banner text={tr("No se pudo leer el uso de la base: {0}", st.error)} retry={st.reload} />
    {:else if st.data}
      {@const d = st.data}
      <div class="total">
        <div class="line">
          <span><span class="big num">{bytesText(d.used_bytes)}</span> <span class="muted">{tr("de {0}", bytesText(d.max_bytes))}</span></span>
          <span class="num muted">{pctText((d.used_bytes / d.max_bytes) * 100)}</span>
        </div>
        <Meter value={d.used_bytes} max={d.max_bytes} label={tr("Uso total de la base")} height={8} />
        <p class="meta">{tr("El tope se cambia en")} <a href={href("settings", "core")}>{tr("General → Tope de la base")}</a>.</p>
      </div>
      <table class="data">
        <thead><tr><th>{tr("Módulo")}</th><th class="r">{tr("Usa")}</th><th class="r">{tr("Su parte")}</th><th>{tr("Uso de su parte")}</th></tr></thead>
        <tbody>
          {#each rows as m (m.name)}
            <tr>
              <td>{MODULE_LABEL[m.name] ?? m.name}</td>
              <td class="r">{bytesText(m.bytes)}</td>
              <td class="r">{bytesText(m.allowed)} <span class="meta">({pctText(m.share * 100)})</span></td>
              <td class="use">
                <Meter value={m.bytes} max={m.allowed} label={tr("Uso de la parte de {0}", MODULE_LABEL[m.name] ?? m.name)} />
                <span class="num">{pctText(m.allowed ? (m.bytes / m.allowed) * 100 : 0)}</span>
              </td>
            </tr>
          {/each}
        </tbody>
      </table>
    {/if}
  </div>
</section>

<style>
  .panel-head :global(svg) {
    color: var(--text-2);
    align-self: flex-start;
    margin-top: 2px;
  }
  .total {
    display: flex;
    flex-direction: column;
    gap: 8px;
    margin-bottom: 18px;
  }
  .line {
    display: flex;
    justify-content: space-between;
    align-items: baseline;
  }
  .big {
    font-size: 20px;
  }
  .use {
    display: flex;
    align-items: center;
    gap: 10px;
    min-width: 200px;
  }
  .use .num {
    width: 40px;
    text-align: right;
    font-size: 12px;
  }
</style>

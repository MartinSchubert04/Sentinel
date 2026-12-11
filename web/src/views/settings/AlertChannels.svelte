<script lang="ts">
  // Settings → Alertas → Canales: cómo está cada canal (prendido, qué le falta, el último
  // envío) y el botón Probar, que manda un mensaje con lo que está guardado.
  import { Send, Megaphone } from "@lucide/svelte";
  import Section from "../../components/Section.svelte";
  import Banner from "../../components/Banner.svelte";
  import StateBadge from "../../components/StateBadge.svelte";
  import { get, post, errText } from "../../lib/api";
  import { resource } from "../../lib/resource.svelte";
  import { tick } from "../../lib/now.svelte";
  import { toast } from "../../lib/toast.svelte";
  import { ago } from "../../lib/format";
  import { SEV_LABEL } from "../../lib/alerts.svelte";
  import type { AlertChannel, AlertChannels } from "../../lib/types";
  import { tr } from "../../lib/i18n";

  let { dirty = false }: { dirty?: boolean } = $props();
  const doc = resource(() => get<AlertChannels>("/api/alerts/channels"), { every: 30_000 });
  let testing = $state<Record<string, boolean>>({});

  async function test(c: AlertChannel) {
    testing[c.id] = true;
    try {
      await post("/api/alerts/test", { channel: c.id });
      toast(tr("{0}: mensaje de prueba enviado", c.label));
    } catch (e) {
      toast(`${c.label}: ${errText(e)}`, "crit", 7000);
    } finally {
      testing[c.id] = false;
      doc.reload();
    }
  }

  const minSev = (c: AlertChannel) => (c.min_severity === "info" ? tr("Todas") : c.min_severity === "warn" ? tr("Warn y critical") : tr("Solo critical"));
</script>

<Section title={tr("Canales")} icon={Megaphone} sub={doc.data ? tr("{0} de {1} prendidos", doc.data.channels.filter((c) => c.enabled && !c.missing).length, doc.data.channels.length) : ""} flush>
  <p class="intro">
    {tr("Por dónde avisan las alertas. Se pueden usar varios a la vez. Probar manda un mensaje con lo guardado{0}.", dirty ? tr(" (guardá antes los cambios)") : "")}
    {#if doc.data}{tr("Los links de los mensajes van a")} {#if doc.data.base_url}<span class="mono">{doc.data.base_url}</span>{:else}{tr("ningún lado: falta la dirección de Sentinel (General)")}{/if}.{/if}
  </p>
  {#if doc.loading}
    <div class="panel-body"><span class="skeleton" style="height: 140px"></span></div>
  {:else if doc.error && !doc.data}
    <div class="panel-body"><Banner text={tr("No se pudo cargar el estado de los canales: {0}", doc.error)} retry={doc.reload} /></div>
  {:else if doc.data}
    <div class="table-wrap">
      <table class="data">
        <thead><tr><th>{tr("Canal")}</th><th>{tr("Estado")}</th><th>{tr("Avisa")}</th><th>Quiet hours</th><th>{tr("Último envío")}</th><th><span class="sr-only">{tr("Probar")}</span></th></tr></thead>
        <tbody>
          {#each doc.data.channels as c (c.id)}
            <tr>
              <td class="name">{c.label}</td>
              <td>
                {#if c.missing}<StateBadge tone="warn" label={tr("Sin configurar")} /><div class="meta">{c.missing}</div>
                {:else if c.enabled}<StateBadge tone="ok" label={tr("Prendido")} />
                {:else}<StateBadge tone="off" label={tr("Apagado")} />{/if}
              </td>
              <td>{minSev(c)}</td>
              <td>{#if c.quiet}{c.quiet}{c.quiet_crit ? tr(", salvo crit") : ""}{:else}<span class="muted">—</span>{/if}</td>
              <td>
                {#if c.last}
                  <StateBadge tone={c.last.ok ? "ok" : "crit"} label={c.last.ok ? tr("Bien") : tr("Falló")} title={c.last.error} />
                  <span class="meta">{c.last.test ? tr("prueba, ") : ""}{ago(c.last.ts, tick.now)}</span>
                  {#if c.last.error}<div class="err">{c.last.error}</div>{/if}
                {:else}<span class="muted">—</span>{/if}
              </td>
              <td class="r">
                <button class="btn sm" disabled={!!c.missing || testing[c.id]} title={c.missing ? tr("No se puede probar: {0}", c.missing) : tr("Mandar un mensaje de prueba")} onclick={() => test(c)}>
                  <Send size={13} /> {testing[c.id] ? tr("Probando…") : tr("Probar")}
                </button>
              </td>
            </tr>
          {/each}
        </tbody>
      </table>
    </div>
    {#if doc.data.ha_services}
      <p class="panel-body hint">
        {tr("Servicios de notify de tu Home Assistant:")}
        {#if doc.data.ha_services.length}{#each doc.data.ha_services as s, i (s)}<code>{s}</code>{i < doc.data.ha_services.length - 1 ? ", " : "."}{/each}{:else}{tr("ninguno.")}{/if}
        {tr("Severity: {0}, {1} y {2}; cada regla tiene la suya en Alertas → Reglas.", SEV_LABEL.info, SEV_LABEL.warn, SEV_LABEL.crit)}
      </p>
    {/if}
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
  .name {
    font-weight: 600;
  }
  .err {
    margin-top: 2px;
    font-size: 12px;
    color: var(--text-2);
    max-width: 48ch;
    overflow-wrap: anywhere;
  }
  .hint {
    font-size: 12.5px;
    color: var(--text-2);
    border-top: 1px solid var(--line);
  }
  .r {
    text-align: right;
  }
</style>

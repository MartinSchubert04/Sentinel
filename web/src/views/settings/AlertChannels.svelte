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

  let { dirty = false }: { dirty?: boolean } = $props();
  const doc = resource(() => get<AlertChannels>("/api/alerts/channels"), { every: 30_000 });
  let testing = $state<Record<string, boolean>>({});

  async function test(c: AlertChannel) {
    testing[c.id] = true;
    try {
      await post("/api/alerts/test", { channel: c.id });
      toast(`${c.label}: mensaje de prueba enviado`);
    } catch (e) {
      toast(`${c.label}: ${errText(e)}`, "crit", 7000);
    } finally {
      testing[c.id] = false;
      doc.reload();
    }
  }

  const minSev = (c: AlertChannel) => (c.min_severity === "info" ? "Todas" : c.min_severity === "warn" ? "Avisos y críticas" : "Solo críticas");
</script>

<Section title="Canales" icon={Megaphone} sub={doc.data ? `${doc.data.channels.filter((c) => c.enabled && !c.missing).length} de ${doc.data.channels.length} prendidos` : ""} flush>
  <p class="intro">
    Por dónde avisan las alertas. Se pueden usar varios a la vez. Probar manda un mensaje con lo guardado{dirty ? " (guardá antes los cambios)" : ""}.
    {#if doc.data}Los links de los mensajes van a {#if doc.data.base_url}<span class="mono">{doc.data.base_url}</span>{:else}ningún lado: falta la dirección de Sentinel (General){/if}.{/if}
  </p>
  {#if doc.loading}
    <div class="panel-body"><span class="skeleton" style="height: 140px"></span></div>
  {:else if doc.error && !doc.data}
    <div class="panel-body"><Banner text="No se pudo cargar el estado de los canales: {doc.error}" retry={doc.reload} /></div>
  {:else if doc.data}
    <div class="table-wrap">
      <table class="data">
        <thead><tr><th>Canal</th><th>Estado</th><th>Avisa</th><th>Silencio</th><th>Último envío</th><th><span class="sr-only">Probar</span></th></tr></thead>
        <tbody>
          {#each doc.data.channels as c (c.id)}
            <tr>
              <td class="name">{c.label}</td>
              <td>
                {#if c.missing}<StateBadge tone="warn" label="Sin configurar" /><div class="meta">{c.missing}</div>
                {:else if c.enabled}<StateBadge tone="ok" label="Prendido" />
                {:else}<StateBadge tone="off" label="Apagado" />{/if}
              </td>
              <td>{minSev(c)}</td>
              <td>{#if c.quiet}{c.quiet}{c.quiet_crit ? ", salvo críticas" : ""}{:else}<span class="muted">—</span>{/if}</td>
              <td>
                {#if c.last}
                  <StateBadge tone={c.last.ok ? "ok" : "crit"} label={c.last.ok ? "Bien" : "Falló"} title={c.last.error} />
                  <span class="meta">{c.last.test ? "prueba, " : ""}{ago(c.last.ts, tick.now)}</span>
                  {#if c.last.error}<div class="err">{c.last.error}</div>{/if}
                {:else}<span class="muted">—</span>{/if}
              </td>
              <td class="r">
                <button class="btn sm" disabled={!!c.missing || testing[c.id]} title={c.missing ? `No se puede probar: ${c.missing}` : "Mandar un mensaje de prueba"} onclick={() => test(c)}>
                  <Send size={13} /> {testing[c.id] ? "Probando…" : "Probar"}
                </button>
              </td>
            </tr>
          {/each}
        </tbody>
      </table>
    </div>
    {#if doc.data.ha_services}
      <p class="panel-body hint">
        Servicios de notify de tu Home Assistant:
        {#if doc.data.ha_services.length}{#each doc.data.ha_services as s, i (s)}<code>{s}</code>{i < doc.data.ha_services.length - 1 ? ", " : "."}{/each}{:else}ninguno.{/if}
        Severidades: {SEV_LABEL.info}, {SEV_LABEL.warn} y {SEV_LABEL.crit}; cada regla tiene la suya en Alertas → Reglas.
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

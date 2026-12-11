<script lang="ts">
  // Versión del agente de un host frente a la última, con el botón para actualizarlo desde
  // acá (lib/agentupdate.ts). Va en el encabezado del detalle del host y en Settings → Hosts.
  // compact: sin la versión adelante (la tabla de Settings la muestra en su columna).
  import { Download, LoaderCircle, Copy, OctagonX } from "@lucide/svelte";
  import { agentVer, requestUpdate, vtag } from "../lib/agentupdate";
  import { errText } from "../lib/api";
  import { toast } from "../lib/toast.svelte";
  import { tick } from "../lib/now.svelte";
  import { ago } from "../lib/format";
  import type { HostSummary } from "../lib/types";
  import { tr } from "../lib/i18n";

  let { host, compact = false }: { host: HostSummary; compact?: boolean } = $props();

  const v = $derived(agentVer(host));
  let busy = $state(false);

  async function update() {
    busy = true;
    try {
      await requestUpdate(host);
      toast(tr("Update pedido: {0} pasa a {1}", host.name, vtag(v.latest)), "info");
    } catch (e) {
      toast(errText(e), "crit", 6000);
    } finally {
      busy = false;
    }
  }

  async function copy(cmd: string) {
    try {
      await navigator.clipboard.writeText(cmd);
      toast(tr("Comando copiado"));
    } catch {
      toast(tr("No se pudo copiar: el comando está en el tooltip"), "crit");
    }
  }
</script>

{#if v.kind === "server"}
  {#if v.version}
    <span class="chip" title={tr("El server no tiene un agente aparte: se actualiza con el deploy, no desde acá.")}>{vtag(v.version)}</span>
  {/if}
{:else if v.kind === "uptodate"}
  <span class="chip" title={v.required !== v.latest && v.version !== v.latest ? tr("El agente está al día: la última versión que cambió algo del agente es la {0}. Las más nuevas (hasta la {1}) solo tocan el server o la web.", vtag(v.required), vtag(v.latest)) : tr("El agente está en la última versión ({0}).", vtag(v.latest))}>{compact ? "" : `${vtag(v.version)} · `}Up to date</span>
{:else if v.kind === "updating"}
  <span class="chip info" title={tr("Pedido {0}: el agente baja {1}, lo verifica y se reinicia. Si en 10 minutos no vuelve con esa versión, queda como Failed.", host.update?.requested ? ago(host.update.requested, tick.now) : '', vtag(v.latest))} role="status">
    <span class="spin"><LoaderCircle size={12} /></span> Updating…
  </span>
{:else if v.kind === "failed"}
  <span class="wrap">
    <span class="chip crit failed" title={tr("Falló el update a {0}: {1}", vtag(v.latest), v.error ?? tr("sin motivo"))}><OctagonX size={12} /> Failed<span class="why">: {v.error ?? tr("sin motivo")}</span></span>
    <button class="btn sm" onclick={update} disabled={busy} title={tr("Volver a pedir el update a {0}", vtag(v.latest))}>
      <Download size={13} /> {busy ? tr("Pidiendo…") : tr("Update a {0}", vtag(v.latest))}
    </button>
  </span>
{:else if v.kind === "behind"}
  <button class="btn sm" onclick={update} disabled={busy} title={tr("El agente es la {0} y este server pide la {1} o más nueva. Baja la {2} del release de GitHub, verifica el SHA-256 y se reinicia solo.", vtag(v.version), vtag(v.required), vtag(v.latest))}>
    <Download size={13} /> {busy ? tr("Pidiendo…") : tr("Update a {0}", vtag(v.latest))}
  </button>
{:else if v.kind === "offline"}
  <button class="btn sm" disabled title={tr("El agente es la {0} y la última es la {1}, pero el host está offline: pedí el update cuando vuelva.", vtag(v.version), vtag(v.latest))}>
    <Download size={13} /> {tr("Update a {0}", vtag(v.latest))}
  </button>
{:else if v.kind === "manual"}
  <button
    class="chip warn manual"
    onclick={() => copy(v.cmd ?? "")}
    title={tr("Este agente necesita un update manual una vez: {0}{1}. Después se actualiza desde acá. Click para copiar el comando.", v.cmd, host.self_update == null && host.os !== 'windows'
      ? tr(" (dos pasadas: la primera baja la versión nueva y la segunda instala el auto-update)")
      : host.os === 'windows'
        ? tr(" (en PowerShell como administrador)")
        : '')}
  >
    {tr("{0}Update manual", compact ? "" : `${vtag(v.version)} · `)} <Copy size={11} />
  </button>
{/if}

<style>
  .wrap {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    min-width: 0;
  }
  .failed {
    max-width: 260px;
    overflow: hidden;
  }
  .why {
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .manual {
    cursor: pointer;
    font-family: inherit;
  }
  .manual:hover {
    background: var(--sel);
  }
  .spin {
    display: inline-flex;
    animation: spin 1s linear infinite;
  }
  @keyframes spin {
    to {
      transform: rotate(360deg);
    }
  }
</style>

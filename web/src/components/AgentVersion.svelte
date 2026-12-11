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

  let { host, compact = false }: { host: HostSummary; compact?: boolean } = $props();

  const v = $derived(agentVer(host));
  let busy = $state(false);

  async function update() {
    busy = true;
    try {
      await requestUpdate(host);
      toast(`Update pedido: ${host.name} pasa a ${vtag(v.latest)}`, "info");
    } catch (e) {
      toast(errText(e), "crit", 6000);
    } finally {
      busy = false;
    }
  }

  async function copy(cmd: string) {
    try {
      await navigator.clipboard.writeText(cmd);
      toast("Comando copiado");
    } catch {
      toast("No se pudo copiar: el comando está en el tooltip", "crit");
    }
  }
</script>

{#if v.kind === "server"}
  {#if v.version}
    <span class="chip" title="El server no tiene un agente aparte: se actualiza con el deploy, no desde acá.">{vtag(v.version)}</span>
  {/if}
{:else if v.kind === "uptodate"}
  <span class="chip" title={v.required !== v.latest && v.version !== v.latest ? `El agente está al día: la última versión que cambió algo del agente es la ${vtag(v.required)}. Las más nuevas (hasta la ${vtag(v.latest)}) solo tocan el server o la web.` : `El agente está en la última versión (${vtag(v.latest)}).`}>{compact ? "" : `${vtag(v.version)} · `}Up to date</span>
{:else if v.kind === "updating"}
  <span class="chip info" title="Pedido {host.update?.requested ? ago(host.update.requested, tick.now) : ''}: el agente baja {vtag(v.latest)}, lo verifica y se reinicia. Si en 10 minutos no vuelve con esa versión, queda como Failed." role="status">
    <span class="spin"><LoaderCircle size={12} /></span> Updating…
  </span>
{:else if v.kind === "failed"}
  <span class="wrap">
    <span class="chip crit failed" title="Falló el update a {vtag(v.latest)}: {v.error ?? 'sin motivo'}"><OctagonX size={12} /> Failed<span class="why">: {v.error ?? "sin motivo"}</span></span>
    <button class="btn sm" onclick={update} disabled={busy} title="Volver a pedir el update a {vtag(v.latest)}">
      <Download size={13} /> {busy ? "Pidiendo…" : `Update a ${vtag(v.latest)}`}
    </button>
  </span>
{:else if v.kind === "behind"}
  <button class="btn sm" onclick={update} disabled={busy} title="El agente es la {vtag(v.version)} y este server pide la {vtag(v.required)} o más nueva. Baja la {vtag(v.latest)} del release de GitHub, verifica el SHA-256 y se reinicia solo.">
    <Download size={13} /> {busy ? "Pidiendo…" : `Update a ${vtag(v.latest)}`}
  </button>
{:else if v.kind === "offline"}
  <button class="btn sm" disabled title="El agente es la {vtag(v.version)} y la última es la {vtag(v.latest)}, pero el host está offline: pedí el update cuando vuelva.">
    <Download size={13} /> Update a {vtag(v.latest)}
  </button>
{:else if v.kind === "manual"}
  <button
    class="chip warn manual"
    onclick={() => copy(v.cmd ?? "")}
    title="Este agente necesita un update manual una vez: {v.cmd}{host.self_update == null && host.os !== 'windows'
      ? ' (dos pasadas: la primera baja la versión nueva y la segunda instala el auto-update)'
      : host.os === 'windows'
        ? ' (en PowerShell como administrador)'
        : ''}. Después se actualiza desde acá. Click para copiar el comando."
  >
    {compact ? "" : `${vtag(v.version)} · `}Update manual <Copy size={11} />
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
